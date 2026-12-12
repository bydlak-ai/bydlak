//! Chunking (R9–R11, KTD17).
//!
//! A file is cut into chunks of about [`TARGET`] bytes. Code and config files
//! are cut on syntax-node boundaries: a node that fits is kept whole and
//! merged with small neighbours, a node that does not fit is split into its
//! children. The cut points are then widened to whole lines, so the chunks of
//! a file are contiguous and cover every line. Other text is cut by lines.

pub mod code;
pub mod config;
pub mod lines;

use std::sync::atomic::{AtomicUsize, Ordering};

use tree_sitter::Node;

use crate::lang::Lang;
use crate::outline::{self, Symbol};

/// The size a chunk aims for, in bytes (KTD17: about 750 characters).
pub const TARGET: usize = 750;

/// A chunk bigger than this, which no syntax boundary could split, is split
/// by lines instead.
pub const HARD_MAX: usize = 2 * TARGET;

/// The chunk size in effect: [`TARGET`] unless [`set_target`] changed it.
static TARGET_BYTES: AtomicUsize = AtomicUsize::new(TARGET);

/// The size a chunk aims for now, in bytes.
pub fn target() -> usize {
    TARGET_BYTES.load(Ordering::Relaxed)
}

/// Changes the chunk size for the whole process. Only the evaluation
/// tooling (`engine/crates/bench`) calls this, to compare chunk sizes; the
/// engine binary always uses [`TARGET`]. Set it before indexing, and keep a
/// disk cache per size: cached chunks do not record the size that cut them.
pub fn set_target(bytes: usize) {
    TARGET_BYTES.store(bytes.max(1), Ordering::Relaxed);
}

/// The size past which a chunk is split by lines: twice [`target`].
fn hard_max() -> usize {
    2 * target()
}

/// How many labels a chunk lists before eliding the rest.
const MAX_LABELS: usize = 4;

/// One indexed piece of a file. Lines are 1-based and inclusive.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Chunk {
    pub start_line: usize,
    pub end_line: usize,
    /// Where the chunk sits: a symbol path (`Server.Handle`), a key path
    /// (`jobs.build.steps[2]`), a block (`resource "aws_s3_bucket" "logs"`),
    /// or empty for plain text.
    pub label: String,
    pub text: String,
}

/// A parsed file: its chunks and, for code, its definitions.
#[derive(Debug, Default)]
pub struct Analysis {
    pub chunks: Vec<Chunk>,
    pub symbols: Vec<Symbol>,
}

/// Chunks `src` according to its language, parsing it once.
pub fn analyze(lang: Lang, src: &str) -> Analysis {
    if lang.is_code() {
        if let Some(tree) = outline::parse(lang, src) {
            let symbols = outline::outline_tree(lang, &tree, src);
            let chunks = code::chunk(&tree, src, &symbols);
            return Analysis { chunks, symbols };
        }
    } else if let Some(chunks) = config::chunk(lang, src) {
        return Analysis {
            chunks,
            symbols: Vec::new(),
        };
    }
    Analysis {
        chunks: lines::chunk(src),
        symbols: Vec::new(),
    }
}

/// A byte range of the source and the labels of what it holds.
#[derive(Debug, Clone)]
pub(crate) struct Seg {
    pub start: usize,
    pub end: usize,
    pub labels: Vec<String>,
}

impl Seg {
    pub fn new(start: usize, end: usize, label: &str) -> Self {
        Seg {
            start,
            end,
            labels: if label.is_empty() {
                Vec::new()
            } else {
                vec![label.to_string()]
            },
        }
    }

    pub fn absorb(&mut self, other: Seg) {
        self.end = self.end.max(other.end);
        for l in other.labels {
            if !self.labels.contains(&l) {
                self.labels.push(l);
            }
        }
    }
}

/// Children to descend into, each with its label. `None` means the node is
/// not a container the format knows.
pub(crate) type Kids<'t> = Option<Vec<(Node<'t>, String)>>;

/// The segments of one child: either the child whole, or its parts.
enum Part {
    Whole(Seg),
    Split(Vec<Seg>),
}

/// Cuts `node` into segments. A node that fits in [`TARGET`] stays whole
/// unless `top` is set; `top` passes down through children that keep the
/// parent's label, so a small file is still cut at its labelled items.
pub(crate) fn segment<'t>(
    node: Node<'t>,
    label: &str,
    top: bool,
    kids: &dyn Fn(Node<'t>, &str) -> Kids<'t>,
) -> Vec<Seg> {
    let whole = || vec![Seg::new(node.start_byte(), node.end_byte(), label)];
    let small = node.byte_range().len() <= target();
    if small && !top {
        return whole();
    }
    let children = match kids(node, label) {
        Some(k) if !k.is_empty() => k,
        _ if small => return whole(),
        _ => {
            let mut c = node.walk();
            let named: Vec<_> = node
                .named_children(&mut c)
                .map(|n| (n, label.to_string()))
                .collect();
            if named.is_empty() {
                return whole();
            }
            named
        }
    };

    let mut parts: Vec<Part> = Vec::with_capacity(children.len());
    let mut pending_comment: Option<usize> = None;
    let last = children.len() - 1;
    for (i, (child, child_label)) in children.into_iter().enumerate() {
        // A comment run goes with the node after it, as its documentation.
        if child.kind().contains("comment") && i < last {
            pending_comment.get_or_insert(child.start_byte());
            continue;
        }
        let child_top = top && child_label == label;
        let mut segs = segment(child, &child_label, child_top, kids);
        if let Some(start) = pending_comment.take() {
            segs[0].start = segs[0].start.min(start);
        }
        let is_whole = segs.len() == 1 && segs[0].end - segs[0].start <= target();
        parts.push(if is_whole {
            Part::Whole(segs.pop().unwrap_or_else(|| unreachable!()))
        } else {
            Part::Split(segs)
        });
    }

    // Merge runs of whole children; split children keep their own cuts.
    let mut out: Vec<Seg> = Vec::new();
    let mut cur: Option<Seg> = None;
    for part in parts {
        match part {
            Part::Whole(seg) => match cur.as_mut() {
                Some(c) if seg.end - c.start <= target() => c.absorb(seg),
                _ => {
                    out.extend(cur.take());
                    cur = Some(seg);
                }
            },
            Part::Split(segs) => {
                out.extend(cur.take());
                out.extend(segs);
            }
        }
    }
    out.extend(cur);
    if out.is_empty() {
        return whole();
    }
    // The node's own header and trailer go with its first and last parts.
    out[0].start = out[0].start.min(node.start_byte());
    if let Some(l) = out.last_mut() {
        l.end = l.end.max(node.end_byte());
    }
    out
}

/// Line starts of a source, for byte-to-line lookups.
pub(crate) struct LineIndex<'a> {
    src: &'a str,
    starts: Vec<usize>,
}

impl<'a> LineIndex<'a> {
    pub fn new(src: &'a str) -> Self {
        let mut starts = vec![0];
        for (i, b) in src.bytes().enumerate() {
            if b == b'\n' && i + 1 < src.len() {
                starts.push(i + 1);
            }
        }
        LineIndex { src, starts }
    }

    /// Number of lines; an empty source has none.
    pub fn len(&self) -> usize {
        if self.src.is_empty() {
            0
        } else {
            self.starts.len()
        }
    }

    /// The byte offset where 0-based line `i` starts.
    pub fn start(&self, i: usize) -> usize {
        self.starts[i]
    }

    /// The 0-based line holding byte `b`.
    pub fn line_of(&self, b: usize) -> usize {
        match self.starts.binary_search(&b) {
            Ok(i) => i,
            Err(i) => i - 1,
        }
    }

    /// The text of 0-based line `i`, without its newline.
    pub fn line(&self, i: usize) -> &'a str {
        let start = self.starts[i];
        let end = self.starts.get(i + 1).copied().unwrap_or(self.src.len());
        self.src[start..end].trim_end_matches(['\n', '\r'])
    }

    /// The text of 0-based lines `first..=last`.
    pub fn text(&self, first: usize, last: usize) -> &'a str {
        let start = self.starts[first];
        let end = self.starts.get(last + 1).copied().unwrap_or(self.src.len());
        self.src[start..end].trim_end_matches(['\n', '\r'])
    }
}

/// Widens segments to whole lines and turns them into contiguous chunks that
/// cover the file. Each chunk starts on the line of its first segment and
/// runs to the line before the next chunk.
pub(crate) fn to_chunks(src: &str, segs: Vec<Seg>) -> Vec<Chunk> {
    let idx = LineIndex::new(src);
    let n = idx.len();
    if n == 0 {
        return Vec::new();
    }
    // (first line, last line, labels); a segment that starts on a line the
    // previous group already reaches joins that group.
    let mut groups: Vec<(usize, usize, Vec<String>)> = Vec::new();
    let clamp = |b: usize| b.min(src.len().saturating_sub(1));
    for seg in segs {
        let line = idx.line_of(clamp(seg.start));
        let end = idx.line_of(clamp(seg.end.saturating_sub(1).max(seg.start)));
        match groups.last_mut() {
            Some((_, e, labels)) if line <= *e => {
                *e = (*e).max(end);
                for x in seg.labels {
                    if !labels.contains(&x) {
                        labels.push(x);
                    }
                }
            }
            _ => groups.push((line, end, seg.labels)),
        }
    }
    if groups.is_empty() {
        groups.push((0, 0, Vec::new()));
    }
    groups[0].0 = 0;

    let mut out = Vec::new();
    for i in 0..groups.len() {
        let first = groups[i].0;
        let mut last = groups.get(i + 1).map_or(n - 1, |g| g.0 - 1);
        while last > first && idx.line(last).trim().is_empty() {
            last -= 1;
        }
        let label = join_labels(&groups[i].2);
        let text = idx.text(first, last);
        if text.len() > hard_max() && last > first {
            out.extend(lines::split(&idx, first, last, &label));
        } else if !text.trim().is_empty() {
            out.push(Chunk {
                start_line: first + 1,
                end_line: last + 1,
                label,
                text: text.to_string(),
            });
        }
    }
    out
}

/// Joins labels for display. Runs of consecutive array items collapse into
/// a range (`steps[0..3]`), and at most [`MAX_LABELS`] entries are listed.
pub(crate) fn join_labels(labels: &[String]) -> String {
    let mut parts: Vec<String> = Vec::new();
    // The open run: its prefix, first and last index.
    let mut run: Option<(&str, usize, usize)> = None;
    let close = |run: Option<(&str, usize, usize)>, parts: &mut Vec<String>| {
        if let Some((p, a, b)) = run {
            parts.push(if a == b {
                format!("{p}[{a}]")
            } else {
                format!("{p}[{a}..{b}]")
            });
        }
    };
    for l in labels.iter().filter(|l| !l.is_empty()) {
        match split_index(l) {
            Some((p, i)) => match run {
                Some((rp, a, b)) if rp == p && i == b + 1 => run = Some((rp, a, i)),
                _ => {
                    close(run.take(), &mut parts);
                    run = Some((p, i, i));
                }
            },
            None => {
                close(run.take(), &mut parts);
                parts.push(l.clone());
            }
        }
    }
    close(run, &mut parts);
    if parts.len() > MAX_LABELS {
        format!("{}, …", parts[..MAX_LABELS].join(", "))
    } else {
        parts.join(", ")
    }
}

/// `jobs.build.steps[2]` -> (`jobs.build.steps`, 2).
fn split_index(label: &str) -> Option<(&str, usize)> {
    let body = label.strip_suffix(']')?;
    let open = body.rfind('[')?;
    let i = body[open + 1..].parse().ok()?;
    Some((&body[..open], i))
}
