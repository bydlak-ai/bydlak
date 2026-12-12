//! Walking a workspace under Bydlak's ignore policy (R13, R15, R16, KTD8).
//!
//! This mirrors the Go policy in `internal/codeintel/policy.go`, which is the
//! authority; the shared fixture in `testdata/ignore-conformance/` keeps the
//! two in step. Each ignore file name is its own matcher: for one name, the
//! files of that name in a path's directory and its ancestors up to the root
//! apply, outermost first, last match wins, and a negation in one file name
//! cannot re-include what another excludes. `.gitignore` applies without a
//! `.git` directory; the global git excludes and `.git/info/exclude` are not
//! read. The default secret-file patterns cannot be re-included.
//!
//! Both blocked and index-only paths stay out of the index, and so do `.git`
//! and vendored dependency directories.

use std::collections::HashMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};

use ignore::gitignore::{Gitignore, GitignoreBuilder};
use ignore::{Match, WalkBuilder, WalkState};

use crate::chunk::{self, Chunk};
use crate::filter::{self, Skip};
use crate::lang::{self, Lang};
use crate::outline::Symbol;

/// The agent-ignore files (R13): a path any of them excludes is blocked.
pub const BLOCK_FILES: &[&str] = &[
    ".agentignore",
    ".bydlakignore",
    ".cursorignore",
    ".geminiignore",
    ".codeiumignore",
    ".aiignore",
    ".sembleignore",
];

/// The index-only ignore files (R15).
pub const INDEX_FILES: &[&str] = &[".gitignore", ".bydlakindexignore", ".cursorindexingignore"];

/// Reports whether `name` (a file name) is one of the ignore files the
/// policy reads, so a change to it changes the policy.
pub fn is_ignore_file(name: &str) -> bool {
    BLOCK_FILES.contains(&name) || INDEX_FILES.contains(&name)
}

/// Secret files kept out of the index by default (R16), in gitignore syntax.
pub const DEFAULT_INDEX_ONLY: &[&str] = &[
    ".env",
    ".env.*",
    "*.pem",
    "*.key",
    "*.p12",
    "*.pfx",
    "id_rsa",
    "id_dsa",
    "id_ecdsa",
    "id_ed25519",
    "credentials.json",
    "**/.aws/credentials",
    ".netrc",
    "*.tfvars",
    "*.tfstate",
    "*.tfstate.backup",
];

/// The policy's verdict on a path.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Class {
    Allowed,
    IndexOnly,
    Blocked,
}

impl Class {
    /// The spelling used by the conformance fixture's `expected.json`.
    pub fn as_str(self) -> &'static str {
        match self {
            Class::Allowed => "allowed",
            Class::IndexOnly => "index_only",
            Class::Blocked => "blocked",
        }
    }
}

/// One directory's ignore files, one matcher per name in
/// `BLOCK_FILES ++ INDEX_FILES` order.
type DirRules = Vec<Option<Gitignore>>;

/// The rules of a directory and its ancestors up to the root, outermost
/// first, leaving out directories without ignore files: they decide nothing.
type Chain = Arc<Vec<Arc<DirRules>>>;

/// Classifies paths under one workspace root. Safe for concurrent use.
///
/// Ignore files are read once per directory and cached for the policy's
/// lifetime; build a new policy to see edits to them.
pub struct Policy {
    root: PathBuf,
    defaults: Gitignore,
    cache: Mutex<HashMap<PathBuf, Arc<DirRules>>>,
    /// Per directory under the root, its [`Chain`]; `None` for a directory
    /// outside the root.
    chains: Mutex<HashMap<PathBuf, Option<Chain>>>,
}

impl Policy {
    /// A policy for the workspace at `root`, which is canonicalized.
    pub fn new(root: &Path) -> Self {
        let root = fs::canonicalize(root).unwrap_or_else(|_| root.to_path_buf());
        let mut b = GitignoreBuilder::new(&root);
        for p in DEFAULT_INDEX_ONLY {
            // The patterns are constants; a bad one would fail every test.
            let _ = b.add_line(None, p);
        }
        let defaults = b.build().unwrap_or_else(|_| Gitignore::empty());
        Policy {
            root,
            defaults,
            cache: Mutex::new(HashMap::new()),
            chains: Mutex::new(HashMap::new()),
        }
    }

    pub fn root(&self) -> &Path {
        &self.root
    }

    fn rules_for(&self, dir: &Path) -> Arc<DirRules> {
        if let Some(r) = self
            .cache
            .lock()
            .unwrap_or_else(|p| p.into_inner())
            .get(dir)
        {
            return Arc::clone(r);
        }
        let rules: DirRules = BLOCK_FILES
            .iter()
            .chain(INDEX_FILES)
            .map(|name| {
                let file = dir.join(name);
                if !file.is_file() {
                    return None;
                }
                let mut b = GitignoreBuilder::new(dir);
                if let Some(e) = b.add(&file) {
                    eprintln!("bydlak-engine: {}: {e}", file.display());
                }
                b.build().ok().filter(|g| !g.is_empty())
            })
            .collect();
        let rules = Arc::new(rules);
        self.cache
            .lock()
            .unwrap_or_else(|p| p.into_inner())
            .insert(dir.to_path_buf(), Arc::clone(&rules));
        rules
    }

    /// The rules that apply in `dir`: its own and its ancestors' up to the
    /// root, outermost first, cached per directory. `None` when `dir` is not
    /// under the root.
    fn chain(&self, dir: &Path) -> Option<Chain> {
        if let Some(c) = self
            .chains
            .lock()
            .unwrap_or_else(|p| p.into_inner())
            .get(dir)
        {
            return c.clone();
        }
        let outer = if dir == self.root {
            Some(Arc::new(Vec::new()))
        } else {
            match dir.parent() {
                Some(parent) => self.chain(parent),
                None => None,
            }
        };
        let chain = outer.map(|outer| {
            let own = self.rules_for(dir);
            if own.iter().all(Option::is_none) {
                outer
            } else {
                let mut v = Vec::with_capacity(outer.len() + 1);
                v.extend(outer.iter().cloned());
                v.push(own);
                Arc::new(v)
            }
        });
        self.chains
            .lock()
            .unwrap_or_else(|p| p.into_inner())
            .insert(dir.to_path_buf(), chain.clone());
        chain
    }

    /// Classifies a path under the root, given relative to it (or absolute
    /// under it). Ancestor directories are checked first: nothing inside an
    /// excluded directory can be re-included.
    pub fn classify(&self, path: &Path, is_dir: bool) -> Class {
        let rel = path.strip_prefix(&self.root).unwrap_or(path);
        let segs: Vec<_> = rel.components().collect();
        if segs.is_empty() {
            return Class::Allowed;
        }
        let names = BLOCK_FILES.len() + INDEX_FILES.len();
        let mut chains: Vec<Arc<DirRules>> = Vec::new();
        let mut index_hit = false;
        let mut dir = self.root.clone();
        for (i, seg) in segs.iter().enumerate() {
            chains.push(self.rules_for(&dir));
            let entry = dir.join(seg);
            let entry_is_dir = is_dir || i + 1 < segs.len();
            for n in 0..BLOCK_FILES.len() {
                if excluded(&chains, n, &entry, entry_is_dir) {
                    return Class::Blocked;
                }
            }
            if !index_hit {
                index_hit =
                    (BLOCK_FILES.len()..names).any(|n| excluded(&chains, n, &entry, entry_is_dir));
            }
            dir = entry;
        }
        if index_hit || self.defaults.matched(&dir, is_dir).is_ignore() {
            return Class::IndexOnly;
        }
        Class::Allowed
    }

    /// Reports whether a walked entry is kept for indexing: neither blocked
    /// nor index-only, by its own name. Its ancestors already passed.
    fn keeps(&self, path: &Path, is_dir: bool) -> bool {
        let Some(parent) = path.parent() else {
            return true;
        };
        let name = path
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or_default();
        if is_dir && (name == ".git" || filter::is_vendored_dir(name)) {
            return false;
        }
        // Every ancestor directory's rules, outermost first.
        let Some(chains) = self.chain(parent) else {
            return true;
        };
        // Without an ignore file in any ancestor, only the defaults apply.
        let names = BLOCK_FILES.len() + INDEX_FILES.len();
        if !chains.is_empty() && (0..names).any(|n| excluded(&chains, n, path, is_dir)) {
            return false;
        }
        !self.defaults.matched(path, is_dir).is_ignore()
    }
}

/// Evaluates ignore file name `n` over a chain of directories, outermost
/// first; the last matching rule decides.
fn excluded(chains: &[Arc<DirRules>], n: usize, path: &Path, is_dir: bool) -> bool {
    let mut verdict = false;
    for rules in chains {
        if let Some(g) = &rules[n] {
            match g.matched(path, is_dir) {
                Match::Ignore(_) => verdict = true,
                Match::Whitelist(_) => verdict = false,
                Match::None => {}
            }
        }
    }
    verdict
}

fn walker(policy: &Arc<Policy>) -> WalkBuilder {
    let mut b = WalkBuilder::new(policy.root());
    b.standard_filters(false)
        .hidden(false)
        .parents(false)
        .ignore(false)
        .git_ignore(false)
        .git_global(false)
        .git_exclude(false)
        .require_git(false)
        .follow_links(false);
    let p = Arc::clone(policy);
    b.filter_entry(move |e| {
        if e.depth() == 0 {
            return true;
        }
        let is_dir = e.file_type().is_some_and(|t| t.is_dir());
        p.keeps(e.path(), is_dir)
    });
    b
}

/// Walks `root` in parallel and returns the files kept for indexing,
/// relative to the root and sorted. Lockfiles, oversized files and other
/// content filters are applied later, by [`collect`].
pub fn walk(root: &Path) -> Vec<PathBuf> {
    walk_with(&Arc::new(Policy::new(root)))
}

/// [`walk`] under an existing policy, whose rules cache it fills.
pub fn walk_with(policy: &Arc<Policy>) -> Vec<PathBuf> {
    let found = Mutex::new(Vec::new());
    walker(policy).build_parallel().run(|| {
        let found = &found;
        let root = policy.root().to_path_buf();
        Box::new(move |entry| {
            if let Ok(e) = entry
                && e.file_type().is_some_and(|t| t.is_file())
                && let Ok(rel) = e.path().strip_prefix(&root)
            {
                found
                    .lock()
                    .unwrap_or_else(|p| p.into_inner())
                    .push(rel.to_path_buf());
            }
            WalkState::Continue
        })
    });
    let mut files = found.into_inner().unwrap_or_else(|p| p.into_inner());
    files.sort();
    files
}

/// One indexed file.
#[derive(Debug)]
pub struct IndexedFile {
    /// Relative to the workspace root.
    pub path: PathBuf,
    pub lang: Lang,
    pub chunks: Vec<Chunk>,
    pub symbols: Vec<Symbol>,
}

/// The result of walking and chunking a workspace.
#[derive(Debug, Default)]
pub struct Collected {
    pub files: Vec<IndexedFile>,
    /// Walked files left out by a content filter, with the reason.
    pub skipped_files: Vec<(PathBuf, Skip)>,
    /// Chunks dropped because they look like secrets (KTD19).
    pub skipped_chunks: usize,
}

/// Reads, filters and chunks one file. `rel` is relative to `root`.
pub fn index_file(root: &Path, rel: &Path) -> Result<(IndexedFile, usize), Skip> {
    let abs = root.join(rel);
    let name = rel.file_name().and_then(|n| n.to_str()).unwrap_or_default();
    if filter::is_lockfile(name) {
        return Err(Skip::Lockfile);
    }
    let meta = fs::metadata(&abs).map_err(|_| Skip::Unreadable)?;
    if meta.len() > filter::MAX_FILE_SIZE {
        return Err(Skip::TooLarge);
    }
    let bytes = fs::read(&abs).map_err(|_| Skip::Unreadable)?;
    let text = filter::check(name, bytes)?;
    let lang = lang::detect(rel, &text);
    let analysis = chunk::analyze(lang, &text);
    let before = analysis.chunks.len();
    let chunks: Vec<Chunk> = analysis
        .chunks
        .into_iter()
        .filter(|c| !filter::looks_secret(&c.text))
        .collect();
    let skipped = before - chunks.len();
    Ok((
        IndexedFile {
            path: rel.to_path_buf(),
            lang,
            chunks,
            symbols: analysis.symbols,
        },
        skipped,
    ))
}

/// Walks `root` in parallel, then filters and chunks every kept file.
/// Results are sorted by path.
pub fn collect(root: &Path) -> Collected {
    let policy = Arc::new(Policy::new(root));
    let out = Mutex::new(Collected::default());
    walker(&policy).build_parallel().run(|| {
        let out = &out;
        let root = policy.root().to_path_buf();
        Box::new(move |entry| {
            let Ok(e) = entry else {
                return WalkState::Continue;
            };
            if !e.file_type().is_some_and(|t| t.is_file()) {
                return WalkState::Continue;
            }
            let Ok(rel) = e.path().strip_prefix(&root) else {
                return WalkState::Continue;
            };
            let result = index_file(&root, rel);
            let mut out = out.lock().unwrap_or_else(|p| p.into_inner());
            match result {
                Ok((file, skipped)) => {
                    out.skipped_chunks += skipped;
                    out.files.push(file);
                }
                Err(why) => out.skipped_files.push((rel.to_path_buf(), why)),
            }
            WalkState::Continue
        })
    });
    let mut c = out.into_inner().unwrap_or_else(|p| p.into_inner());
    c.files.sort_by(|a, b| a.path.cmp(&b.path));
    c.skipped_files.sort();
    c
}
