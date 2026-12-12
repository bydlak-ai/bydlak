//! Line chunks: the fallback for text without a grammar (R11), and for any
//! piece no syntax boundary could split.

use super::{Chunk, LineIndex, target};

/// Cuts a whole file into runs of lines of about [`target`] bytes.
pub fn chunk(src: &str) -> Vec<Chunk> {
    let idx = LineIndex::new(src);
    if idx.len() == 0 {
        return Vec::new();
    }
    split(&idx, 0, idx.len() - 1, "")
}

/// Cuts 0-based lines `first..=last` into contiguous runs of about
/// [`target`] bytes, each at least one line. Runs of blank lines only are
/// dropped.
pub(crate) fn split(idx: &LineIndex, first: usize, last: usize, label: &str) -> Vec<Chunk> {
    let mut out = Vec::new();
    let mut start = first;
    let mut size = 0;
    for i in first..=last {
        let len = idx.line(i).len() + 1;
        if i > start && size + len > target() {
            push(&mut out, idx, start, i - 1, label);
            start = i;
            size = 0;
        }
        size += len;
    }
    push(&mut out, idx, start, last, label);
    out
}

fn push(out: &mut Vec<Chunk>, idx: &LineIndex, first: usize, mut last: usize, label: &str) {
    while last > first && idx.line(last).trim().is_empty() {
        last -= 1;
    }
    let text = idx.text(first, last);
    if text.trim().is_empty() {
        return;
    }
    out.push(Chunk {
        start_line: first + 1,
        end_line: last + 1,
        label: label.to_string(),
        text: text.to_string(),
    });
}
