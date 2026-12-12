//! One workspace's engine: initial indexing, freshness, the disk cache and
//! the answers to the search tools (R5–R8, R20, KTD13, KTD15, KTD16).
//!
//! The index lives in memory behind a read-write lock. Files are indexed in
//! batches, each embedded and inserted as soon as it is ready, so searches
//! work during indexing and report how much is covered. Every change to the
//! index (a batch, a scan, a `bydlak/changed`) runs under one update mutex,
//! taken per batch so change notifications never wait for a whole walk.

use std::collections::{HashMap, HashSet};
use std::fs;
use std::panic::{self, AssertUnwindSafe};
use std::path::{Component, Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex, RwLock};
use std::thread;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use rayon::prelude::*;
use serde_json::{Value, json};

use crate::cache::{self, Access, CachedChunk, CachedFile, Store};
use crate::crash;
use crate::embed;
use crate::filter::{self, Skip};
use crate::fresh::{COOLDOWN, Clock, Fresh, SystemClock};
use crate::index::{self, Index, Outcome, Prepared, under};
use crate::lang::Lang;
use crate::lexical::Mode;
use crate::outline::{self, Symbol};
use crate::rank::abstain::{self, Floors};
use crate::render;
use crate::walk::{self, Class, Policy};

/// Files read, chunked and embedded per indexing batch.
pub const BATCH_FILES: usize = 64;

pub struct Options {
    pub root: PathBuf,
    /// The cache directory (`--cache`); `None` keeps the index in memory.
    pub cache: Option<PathBuf>,
    pub lexical: Mode,
    pub clock: Arc<dyn Clock>,
    /// Evict other workspaces' caches when opening ours for writing.
    pub evict: bool,
    /// Overrides the calibrated abstention floors.
    pub floors: Option<Floors>,
    /// Called after each initial indexing batch with the files done so far;
    /// tests use it to pause indexing part-way.
    pub on_batch: Option<Arc<dyn Fn(usize) + Send + Sync>>,
    /// The pause before retrying a failed initial index, multiplied by the
    /// attempt number.
    pub retry_pause: Duration,
}

/// How many times the initial index is tried before the engine reports
/// itself failed.
pub const INDEX_ATTEMPTS: u32 = 3;

impl Options {
    pub fn new(root: impl Into<PathBuf>) -> Self {
        Options {
            root: root.into(),
            cache: None,
            lexical: Mode::Bm25,
            clock: Arc::new(SystemClock::default()),
            evict: false,
            floors: None,
            on_batch: None,
            retry_pause: Duration::from_secs(2),
        }
    }
}

#[derive(Default)]
struct Progress {
    indexing: bool,
    total: usize,
    done: usize,
    last_refresh: u64,
    /// Set when every attempt at the initial index panicked.
    failed: Option<Failure>,
}

/// Why the initial index failed, as `bydlak/status` reports it.
struct Failure {
    message: String,
    location: Option<String>,
    attempts: u32,
}

/// What happened to one path when it was (re)read.
enum Read {
    /// The file, its chunks, and whether the cache held it with the same
    /// mtime and size.
    Indexed(Prepared, Vec<(CachedChunk, Option<Arc<[f32]>>)>, bool),
    Skipped(String, u64, u64, Skip),
    Gone(String),
}

pub struct Engine {
    root: PathBuf,
    mode: Mode,
    floors: Floors,
    index: RwLock<Index>,
    update: Mutex<()>,
    /// Held for a whole save, so the periodic, end-of-index and shutdown
    /// saves never write the cache file at the same time.
    saving: Mutex<()>,
    vecs: Mutex<HashMap<u128, Arc<[f32]>>>,
    progress: Mutex<Progress>,
    fresh: Fresh,
    clock: Arc<dyn Clock>,
    store: Option<Store>,
    embedded: AtomicU64,
    dirty: AtomicBool,
    checked: Mutex<HashMap<String, Duration>>,
    skipped: Mutex<HashMap<String, (u64, u64, Skip)>>,
    /// The ignore policy of the last full walk, which `bydlak/changed`
    /// classifies paths with; rebuilt when an ignore file changes.
    policy: Mutex<Arc<Policy>>,
    on_batch: Option<Arc<dyn Fn(usize) + Send + Sync>>,
    retry_pause: Duration,
}

fn stat(path: &Path) -> Option<(u64, u64)> {
    let m = fs::metadata(path).ok()?;
    if !m.is_file() {
        return None;
    }
    let mtime = m
        .modified()
        .ok()
        .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
        .map_or(0, |d| d.as_nanos() as u64);
    Some((mtime, m.len()))
}

fn slash(p: &Path) -> String {
    p.components()
        .filter_map(|c| match c {
            Component::Normal(s) => s.to_str(),
            _ => None,
        })
        .collect::<Vec<_>>()
        .join("/")
}

impl Engine {
    /// Opens the engine for a workspace: takes the cache's writer lock if it
    /// is free and, when asked, evicts other workspaces' caches. Indexing
    /// starts with [`Engine::start`] or [`Engine::index_all`].
    pub fn open(opts: Options) -> Arc<Engine> {
        let root = fs::canonicalize(&opts.root).unwrap_or(opts.root);
        let store = opts.cache.as_ref().map(|dir| {
            let s = Store::open(dir, embed::DENSE_MODEL_ID, &root.to_string_lossy());
            if opts.evict
                && s.access() == Access::ReadWrite
                && let Some(parent) = dir.parent()
            {
                for d in cache::evict(
                    parent,
                    dir,
                    SystemTime::now(),
                    cache::MAX_TOTAL,
                    cache::MAX_AGE,
                ) {
                    eprintln!("bydlak-engine: evicted index cache {}", d.display());
                }
            }
            s
        });
        let policy = Arc::new(Policy::new(&root));
        Arc::new(Engine {
            root,
            mode: opts.lexical,
            floors: opts.floors.unwrap_or(abstain::floors(opts.lexical)),
            index: RwLock::new(Index::new(opts.lexical)),
            update: Mutex::new(()),
            vecs: Mutex::new(HashMap::new()),
            progress: Mutex::new(Progress {
                indexing: true,
                ..Progress::default()
            }),
            fresh: Fresh::default(),
            clock: opts.clock,
            store,
            embedded: AtomicU64::new(0),
            saving: Mutex::new(()),
            dirty: AtomicBool::new(false),
            checked: Mutex::new(HashMap::new()),
            skipped: Mutex::new(HashMap::new()),
            policy: Mutex::new(policy),
            on_batch: opts.on_batch,
            retry_pause: opts.retry_pause,
        })
    }

    /// Indexes in a background thread. The dense model loads in another, so
    /// the first query after a warm start does not wait for it.
    pub fn start(self: &Arc<Self>) {
        thread::spawn(embed::dim);
        crash::install_hook();
        let e = Arc::clone(self);
        thread::spawn(move || e.index_with_retries());
    }

    /// Runs the initial index, trying again when it panics. After
    /// [`INDEX_ATTEMPTS`] panics the engine reports itself failed and stops
    /// its periodic work; Bydlak shows the failure and falls back to grep.
    fn index_with_retries(&self) {
        for attempt in 1..=INDEX_ATTEMPTS {
            let Err(payload) = panic::catch_unwind(AssertUnwindSafe(|| self.index_all())) else {
                return;
            };
            let message = crash::message(&*payload);
            eprintln!(
                "bydlak-engine: indexing failed (attempt {attempt} of {INDEX_ATTEMPTS}): {message}"
            );
            if attempt == INDEX_ATTEMPTS {
                let mut p = self.lock_progress();
                p.indexing = false;
                p.failed = Some(Failure {
                    message,
                    location: crash::last_location(),
                    attempts: attempt,
                });
                return;
            }
            thread::sleep(self.retry_pause * attempt);
        }
    }

    pub fn root(&self) -> &Path {
        &self.root
    }

    /// How many chunk texts this engine has embedded (tests check warm
    /// restarts embed nothing).
    pub fn embedded(&self) -> u64 {
        self.embedded.load(Ordering::SeqCst)
    }

    pub fn is_ready(&self) -> bool {
        let p = self.lock_progress();
        !p.indexing && p.failed.is_none()
    }

    pub fn cache_access(&self) -> Option<Access> {
        self.store.as_ref().map(Store::access)
    }

    fn lock_progress(&self) -> std::sync::MutexGuard<'_, Progress> {
        self.progress.lock().unwrap_or_else(|p| p.into_inner())
    }

    fn read_index(&self) -> std::sync::RwLockReadGuard<'_, Index> {
        self.index.read().unwrap_or_else(|p| p.into_inner())
    }

    fn write_index(&self) -> std::sync::RwLockWriteGuard<'_, Index> {
        self.index.write().unwrap_or_else(|p| p.into_inner())
    }

    /// Walks the workspace and indexes every file, reusing cached chunks
    /// and embeddings for unchanged files, then saves the cache.
    pub fn index_all(&self) {
        let mut cached: HashMap<String, CachedFile> =
            match self.store.as_ref().and_then(Store::load) {
                Some(snap) => {
                    let mut v = self.vecs.lock().unwrap_or_else(|p| p.into_inner());
                    for (h, vec) in snap.vectors {
                        if vec.len() == snap.dim {
                            v.insert(h, Arc::from(vec));
                        }
                    }
                    snap.files
                        .into_iter()
                        .map(|f| (f.path.clone(), f))
                        .collect()
                }
                None => HashMap::new(),
            };
        let had_cache = !cached.is_empty();
        let files = self.walk();
        {
            let mut p = self.lock_progress();
            p.indexing = true;
            p.total = files.len();
            p.done = 0;
        }
        let found: HashSet<String> = files.iter().map(|p| slash(p)).collect();
        for batch in files.chunks(BATCH_FILES) {
            let _u = self.update.lock().unwrap_or_else(|p| p.into_inner());
            let rels: Vec<String> = batch.iter().map(|p| slash(p)).collect();
            self.reindex_locked(&rels, &mut cached);
            let done = {
                let mut p = self.lock_progress();
                p.done += batch.len();
                p.done
            };
            drop(_u);
            if let Some(f) = &self.on_batch {
                f(done);
            }
        }
        // Cached files that are gone count as a change.
        if had_cache && cached.keys().any(|k| !found.contains(k)) {
            self.dirty.store(true, Ordering::SeqCst);
        }
        if !had_cache {
            self.dirty.store(true, Ordering::SeqCst);
        }
        // Embeddings of chunks that no longer exist are not kept.
        let live = self.read_index().vectors();
        *self.vecs.lock().unwrap_or_else(|p| p.into_inner()) = live;
        let now = self.clock.now();
        self.fresh.scanned(now);
        {
            let mut p = self.lock_progress();
            p.indexing = false;
            p.last_refresh = cache::unix_now();
        }
        if self.dirty.load(Ordering::SeqCst) {
            self.save();
        }
        if self.fresh.take() {
            self.scan();
        }
    }

    /// Reads, chunks and embeds `rels` and applies the result. The cache
    /// entries of `rels` are taken out of `cached`, so their chunks and
    /// symbols move into the index instead of being copied. The caller holds
    /// the update mutex.
    fn reindex_locked(&self, rels: &[String], cached: &mut HashMap<String, CachedFile>) {
        let inputs: Vec<(&String, Option<CachedFile>)> =
            rels.iter().map(|rel| (rel, cached.remove(rel))).collect();
        let reads: Vec<Read> = inputs
            .into_par_iter()
            .map(|(rel, c)| self.read_file(rel, c))
            .collect();
        let mut hashes: Vec<u128> = Vec::new();
        let mut texts: Vec<String> = Vec::new();
        {
            let vecs = self.vecs.lock().unwrap_or_else(|p| p.into_inner());
            let mut seen = HashSet::new();
            for r in &reads {
                if let Read::Indexed(_, chunks, _) = r {
                    for (c, v) in chunks {
                        if v.is_none() && !vecs.contains_key(&c.hash) && seen.insert(c.hash) {
                            hashes.push(c.hash);
                            texts.push(c.text.clone());
                        }
                    }
                }
            }
        }
        if !texts.is_empty() {
            let embedded = embed::embed_documents(&texts);
            self.embedded
                .fetch_add(texts.len() as u64, Ordering::SeqCst);
            let mut vecs = self.vecs.lock().unwrap_or_else(|p| p.into_inner());
            for (h, v) in hashes.into_iter().zip(embedded) {
                vecs.insert(h, Arc::from(v));
            }
        }
        let now = self.clock.now();
        let mut prepared = Vec::new();
        let mut gone = Vec::new();
        {
            let vecs = self.vecs.lock().unwrap_or_else(|p| p.into_inner());
            let mut skipped = self.skipped.lock().unwrap_or_else(|p| p.into_inner());
            let mut checked = self.checked.lock().unwrap_or_else(|p| p.into_inner());
            for r in reads {
                match r {
                    Read::Indexed(mut p, chunks, unchanged) => {
                        p.chunks = chunks
                            .into_iter()
                            .map(|(c, v)| {
                                let v = v
                                    .or_else(|| vecs.get(&c.hash).cloned())
                                    .unwrap_or_else(|| Arc::from(vec![0.0; embed::dim()]));
                                (c, v)
                            })
                            .collect();
                        skipped.remove(&p.path);
                        checked.insert(p.path.clone(), now);
                        if !unchanged {
                            self.dirty.store(true, Ordering::SeqCst);
                        }
                        prepared.push(p);
                    }
                    Read::Skipped(path, m, s, why) => {
                        checked.insert(path.clone(), now);
                        skipped.insert(path.clone(), (m, s, why));
                        gone.push(path);
                    }
                    Read::Gone(path) => {
                        checked.remove(&path);
                        skipped.remove(&path);
                        gone.push(path);
                    }
                }
            }
        }
        // Tokenizing (or sparse encoding) runs before the write lock, which
        // then covers only the merge.
        let lex = index::prepare_lexical(self.mode, &prepared);
        let mut idx = self.write_index();
        for g in gone {
            if idx.remove(&g) {
                self.dirty.store(true, Ordering::SeqCst);
            }
        }
        idx.insert_prepared(prepared, lex);
    }

    fn read_file(&self, rel: &str, cached: Option<CachedFile>) -> Read {
        let abs = self.root.join(rel);
        let Some((mtime, size)) = stat(&abs) else {
            return Read::Gone(rel.to_string());
        };
        let unchanged = cached
            .as_ref()
            .is_some_and(|c| c.mtime_ns == mtime && c.size == size);
        if let Some(c) = cached
            && unchanged
            && let Some(lang) = Lang::from_name(&c.lang)
        {
            let chunks = c.chunks.into_iter().map(|ch| (ch, None)).collect();
            return Read::Indexed(
                Prepared {
                    path: rel.to_string(),
                    lang,
                    mtime_ns: mtime,
                    size,
                    skipped_secrets: c.skipped_secrets,
                    chunks: Vec::new(),
                    symbols: c.symbols,
                },
                chunks,
                unchanged,
            );
        }
        match walk::index_file(&self.root, Path::new(rel)) {
            Ok((f, skipped)) => {
                let chunks = f
                    .chunks
                    .into_iter()
                    .map(|c| {
                        (
                            CachedChunk {
                                hash: cache::content_hash(&c.text),
                                start_line: c.start_line,
                                end_line: c.end_line,
                                label: c.label,
                                text: c.text,
                            },
                            None,
                        )
                    })
                    .collect();
                Read::Indexed(
                    Prepared {
                        path: rel.to_string(),
                        lang: f.lang,
                        mtime_ns: mtime,
                        size,
                        skipped_secrets: skipped as u32,
                        chunks: Vec::new(),
                        symbols: f.symbols,
                    },
                    chunks,
                    unchanged,
                )
            }
            Err(Skip::Unreadable) if !abs.exists() => Read::Gone(rel.to_string()),
            Err(why) => Read::Skipped(rel.to_string(), mtime, size, why),
        }
    }

    /// Re-indexes `rels` (relative paths) now.
    fn reindex(&self, rels: &[String]) {
        if rels.is_empty() {
            return;
        }
        let _u = self.update.lock().unwrap_or_else(|p| p.into_inner());
        for batch in rels.chunks(BATCH_FILES) {
            self.reindex_locked(batch, &mut HashMap::new());
        }
    }

    /// The mtime and size scan: walks the workspace, re-indexes new and
    /// changed files and drops files that are gone or now excluded.
    pub fn scan(&self) {
        let found: Vec<String> = self.walk().iter().map(|p| slash(p)).collect();
        let set: HashSet<&str> = found.iter().map(String::as_str).collect();
        let stale: Vec<String> = {
            let idx = self.read_index();
            let skipped = self.skipped.lock().unwrap_or_else(|p| p.into_inner());
            found
                .par_iter()
                .filter(|rel| {
                    let now = stat(&self.root.join(rel.as_str()));
                    let known = idx
                        .file(rel)
                        .map(|f| (f.mtime_ns, f.size))
                        .or_else(|| skipped.get(rel.as_str()).map(|s| (s.0, s.1)));
                    now.is_none() || now != known
                })
                .cloned()
                .collect()
        };
        let removed: Vec<String> = self
            .read_index()
            .files()
            .keys()
            .filter(|k| !set.contains(k.as_str()))
            .cloned()
            .collect();
        if !removed.is_empty() {
            let _u = self.update.lock().unwrap_or_else(|p| p.into_inner());
            let mut idx = self.write_index();
            for r in &removed {
                idx.remove(r);
            }
            self.dirty.store(true, Ordering::SeqCst);
        }
        self.skipped
            .lock()
            .unwrap_or_else(|p| p.into_inner())
            .retain(|k, _| set.contains(k.as_str()));
        self.reindex(&stale);
        self.fresh.scanned(self.clock.now());
        self.lock_progress().last_refresh = cache::unix_now();
    }

    /// Walks the workspace under a freshly read ignore policy, which then
    /// replaces the one `bydlak/changed` uses.
    fn walk(&self) -> Vec<PathBuf> {
        let policy = Arc::new(Policy::new(&self.root));
        let files = walk::walk_with(&policy);
        *self.policy.lock().unwrap_or_else(|p| p.into_inner()) = policy;
        files
    }

    /// The policy for classifying changed paths. When `rels` include an
    /// ignore file, the policy is rebuilt first, so the edit applies to
    /// every path of this notice and after it.
    fn policy_for(&self, rels: &[String]) -> Arc<Policy> {
        let mut policy = self.policy.lock().unwrap_or_else(|p| p.into_inner());
        let ignore_changed = rels
            .iter()
            .any(|r| walk::is_ignore_file(r.rsplit('/').next().unwrap_or(r)));
        if ignore_changed {
            *policy = Arc::new(Policy::new(&self.root));
        }
        Arc::clone(&policy)
    }

    /// Resolves a path from a tool call or change notice to one relative to
    /// the root. `None` when it is outside the workspace.
    pub fn relative(&self, path: &str) -> Option<String> {
        let p = Path::new(path);
        let rel = if p.is_absolute() {
            let canon = fs::canonicalize(p).ok().or_else(|| {
                // A deleted file: canonicalize its parent.
                let parent = fs::canonicalize(p.parent()?).ok()?;
                Some(parent.join(p.file_name()?))
            });
            match canon {
                Some(c) => c.strip_prefix(&self.root).ok()?.to_path_buf(),
                None => p.strip_prefix(&self.root).ok()?.to_path_buf(),
            }
        } else {
            p.to_path_buf()
        };
        if rel.components().any(|c| matches!(c, Component::ParentDir)) {
            return None;
        }
        Some(slash(&rel))
    }

    /// Handles `bydlak/changed {paths}`: each path is re-read now, or
    /// dropped when it is gone or excluded. A directory triggers a scan.
    pub fn changed(&self, paths: &[String]) {
        let resolved: Vec<String> = paths.iter().filter_map(|p| self.relative(p)).collect();
        let policy = self.policy_for(&resolved);
        let mut rels = Vec::new();
        let mut drop = Vec::new();
        for rel in resolved {
            if rel.is_empty() || self.root.join(&rel).is_dir() {
                // A directory changed: scan it all, or after the initial
                // walk if that is still running.
                if self.is_ready() {
                    self.scan();
                } else {
                    self.fresh.request();
                }
                continue;
            }
            let hidden = rel
                .split('/')
                .any(|seg| seg == ".git" || filter::is_vendored_dir(seg));
            if hidden || policy.classify(Path::new(&rel), false) != Class::Allowed {
                drop.push(rel);
            } else {
                rels.push(rel);
            }
        }
        if !drop.is_empty() {
            let _u = self.update.lock().unwrap_or_else(|p| p.into_inner());
            let mut idx = self.write_index();
            for d in &drop {
                if idx.remove(d) {
                    self.dirty.store(true, Ordering::SeqCst);
                }
            }
        }
        self.reindex(&rels);
    }

    /// Handles `bydlak/changed {rescan: true}`: a scan runs before the next
    /// query.
    pub fn request_rescan(&self) {
        self.fresh.request();
    }

    /// The periodic work: the 30 s scan and saving a dirty index.
    pub fn tick(&self) {
        if !self.is_ready() {
            return;
        }
        let now = self.clock.now();
        if self.fresh.scan_due(now) {
            self.scan();
        }
        if self.dirty.load(Ordering::SeqCst) && self.fresh.save_due(now) {
            self.save();
        }
    }

    /// Writes the index to the cache when it changed. A no-op without a
    /// cache or in read-only mode.
    pub fn save(&self) {
        let _saving = self.saving.lock().unwrap_or_else(|p| p.into_inner());
        self.save_locked();
    }

    /// Saves if anything changed since the last save, for shutdown. It waits
    /// for a save already running, so the process never exits mid-write.
    pub fn save_if_dirty(&self) {
        let _saving = self.saving.lock().unwrap_or_else(|p| p.into_inner());
        if self.dirty.load(Ordering::SeqCst) && self.is_ready() {
            self.save_locked();
        }
    }

    /// The body of a save; the caller holds `saving`.
    fn save_locked(&self) {
        let Some(store) = &self.store else { return };
        if store.access() != Access::ReadWrite {
            return;
        }
        // Cleared before encoding, so a change made while this save runs
        // marks the index dirty again for the next one.
        self.dirty.store(false, Ordering::SeqCst);
        // Encoded under the read lock, written after it.
        let encoded = self.read_index().encode(embed::dim());
        if let Err(e) = store.save_encoded(encoded) {
            self.dirty.store(true, Ordering::SeqCst);
            eprintln!("bydlak-engine: writing index cache: {e}");
        }
        self.fresh.saved(self.clock.now());
    }

    /// Re-checks the files of `paths` last checked more than [`COOLDOWN`]
    /// ago, and re-indexes those that changed. Reports whether any did.
    fn recheck(&self, paths: &[String]) -> bool {
        let now = self.clock.now();
        let due: Vec<String> = {
            let mut checked = self.checked.lock().unwrap_or_else(|p| p.into_inner());
            paths
                .iter()
                .filter(|p| {
                    let due = checked
                        .get(p.as_str())
                        .is_none_or(|t| now.saturating_sub(*t) >= COOLDOWN);
                    if due {
                        checked.insert((*p).clone(), now);
                    }
                    due
                })
                .cloned()
                .collect()
        };
        let changed: Vec<String> = {
            let idx = self.read_index();
            due.into_iter()
                .filter(|p| {
                    let known = idx.file(p).map(|f| (f.mtime_ns, f.size));
                    stat(&self.root.join(p)) != known
                })
                .collect()
        };
        if changed.is_empty() {
            return false;
        }
        self.reindex(&changed);
        true
    }

    fn header(&self) -> render::Header {
        let p = self.lock_progress();
        let files = self.read_index().file_count();
        render::Header {
            indexing: p.indexing,
            done: p.done,
            total: p.total,
            files,
            stale: self.fresh.pending(),
        }
    }

    /// Answers `search_code`. Returns the text for the model and the
    /// per-hit details for the UI (`_meta`).
    pub fn search(&self, query: &str, path: Option<&str>, budget: Option<i64>) -> (String, Value) {
        if self.fresh.pending() && self.is_ready() && self.fresh.take() {
            self.scan();
        }
        let prefix = match path {
            Some(p) if !p.is_empty() => match self.relative(p) {
                Some(r) => Some(r),
                None => {
                    return (
                        format!("{path:?} is outside the workspace.", path = p),
                        json!({}),
                    );
                }
            },
            _ => None,
        };
        let budget = render::budget(budget);
        let top_k = render::top_k(budget);
        let header = self.header();
        if header.files == 0 {
            return (render::not_ready(&header), json!({"state": header.state()}));
        }
        let qvec = embed::embed_query(query);
        let mut outcome =
            self.read_index()
                .search(query, &qvec, top_k, prefix.as_deref(), self.floors);
        let paths: Vec<String> = {
            let mut v: Vec<String> = outcome.hits.iter().map(|h| h.path.to_string()).collect();
            v.dedup();
            v
        };
        if self.recheck(&paths) {
            outcome = self
                .read_index()
                .search(query, &qvec, top_k, prefix.as_deref(), self.floors);
        }
        let header = self.header();
        if outcome.hits.is_empty() && prefix.is_some() {
            let any = self
                .read_index()
                .files()
                .keys()
                .any(|k| under(k, prefix.as_deref().unwrap_or("")));
            if !any {
                return (
                    format!(
                        "{}\nNo indexed files under {:?}.",
                        header.line(),
                        prefix.unwrap_or_default()
                    ),
                    json!({"state": header.state()}),
                );
            }
        }
        render::results(&header, query, &outcome, budget, self.mode)
    }

    /// The ranked hits for a query, unrendered: the parity test and the
    /// evaluation tooling compare them with Python Semble.
    pub fn search_outcome(&self, query: &str, top_k: usize, prefix: Option<&str>) -> Outcome {
        let qvec = embed::embed_query(query);
        self.read_index()
            .search(query, &qvec, top_k, prefix, self.floors)
    }

    /// The indexed files under `rel` (a file or directory), with symbols.
    pub fn outline(&self, rel: &str) -> Option<String> {
        let idx = self.read_index();
        let files: Vec<(&String, &Vec<Symbol>)> = idx
            .files()
            .iter()
            .filter(|(p, _)| under(p, rel))
            .map(|(p, f)| (p, &f.symbols))
            .collect();
        if files.is_empty() {
            return None;
        }
        let mut out = String::new();
        let mut lines = 0;
        let mut shown = 0;
        for (path, syms) in &files {
            if lines >= render::MAX_LIST_LINES {
                break;
            }
            shown += 1;
            out.push_str(path);
            out.push('\n');
            lines += 1;
            if syms.is_empty() {
                out.push_str("  (no symbols)\n");
                lines += 1;
            }
            for s in syms.iter() {
                out.push_str(&format!(
                    "  {}-{} {} {}\n",
                    s.start_line,
                    s.end_line,
                    s.kind,
                    s.qualified()
                ));
                lines += 1;
            }
        }
        if shown < files.len() {
            out.push_str(&format!(
                "… {} more files; outline a subdirectory to see them.\n",
                files.len() - shown
            ));
        }
        Some(out.trim_end().to_string())
    }

    /// Definitions named `name` across the index, or under `rel`.
    pub fn find_symbol(&self, name: &str, rel: Option<&str>) -> Vec<String> {
        let idx = self.read_index();
        let mut out = Vec::new();
        for (path, f) in idx.files() {
            if rel.is_some_and(|r| !under(path, r)) {
                continue;
            }
            for s in outline::find_symbol(&f.symbols, name) {
                out.push(format!(
                    "{path}:{}-{} {} {}",
                    s.start_line,
                    s.end_line,
                    s.kind,
                    s.qualified()
                ));
            }
        }
        out
    }

    /// Reports whether the index holds `rel` as a file.
    pub fn has_file(&self, rel: &str) -> bool {
        self.read_index().file(rel).is_some()
    }

    /// The `bydlak/status` answer. `state`, `files` and `chunks` are what
    /// Bydlak's supervisor reads; the rest is for the UI and CLI.
    pub fn status(&self) -> Value {
        let p = self.lock_progress();
        let idx = self.read_index();
        let languages = idx.languages();
        let secrets = idx.skipped_secrets();
        let skipped = self.skipped.lock().unwrap_or_else(|p| p.into_inner()).len();
        let coverage = if p.indexing {
            if p.total == 0 {
                0.0
            } else {
                (p.done as f64 * 1000.0 / p.total as f64).floor() / 10.0
            }
        } else {
            100.0
        };
        let state = if p.failed.is_some() {
            "failed"
        } else if p.indexing {
            "indexing"
        } else {
            "ready"
        };
        let mut v = json!({
            "state": state,
            "files": idx.file_count(),
            "chunks": idx.chunk_count(),
            "progress": {"done": p.done, "total": p.total},
            "coverage": coverage,
            "skipped_files": skipped,
            "skipped_secrets": secrets,
            "languages": languages,
            "last_refresh": p.last_refresh,
            "stale": self.fresh.pending(),
            "cache": self.store.as_ref().map_or("off", |s| s.access().name()),
            "lexical": self.mode.name(),
            "embedded": self.embedded(),
        });
        if let Some(f) = &p.failed {
            v["failure"] = json!({
                "message": f.message,
                "location": f.location,
                "attempts": f.attempts,
            });
        }
        v
    }
}
