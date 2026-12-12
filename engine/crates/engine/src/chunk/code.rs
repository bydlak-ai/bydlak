//! Structure-aware chunks for the full-support languages (R9).
//!
//! Definitions that fit stay whole; one that does not is split at its
//! statements, so a long function becomes contiguous sub-chunks. Each chunk
//! is labelled with the symbol paths it defines, or, for a piece of a long
//! definition, the path of the definition it sits in.

use tree_sitter::Tree;

use super::{Chunk, join_labels, segment, to_chunks};
use crate::outline::Symbol;

/// Chunks a parsed code file and labels the chunks from its outline.
pub fn chunk(tree: &Tree, src: &str, symbols: &[Symbol]) -> Vec<Chunk> {
    let segs = segment(tree.root_node(), "", false, &|_, _| None);
    let mut chunks = to_chunks(src, segs);
    for c in &mut chunks {
        c.label = label_for(c.start_line, c.end_line, symbols);
    }
    chunks
}

/// The symbol paths defined in lines `first..=last`, outermost only; or, when
/// none starts there, the innermost definition the lines sit in.
fn label_for(first: usize, last: usize, symbols: &[Symbol]) -> String {
    let inside: Vec<&Symbol> = symbols
        .iter()
        .filter(|s| s.start_line >= first && s.start_line <= last)
        .collect();
    if !inside.is_empty() {
        // Leave out definitions nested in another one listed, such as the
        // methods inside a class.
        let outer: Vec<String> = inside
            .iter()
            .filter(|s| {
                !inside.iter().any(|o| {
                    !std::ptr::eq(*o, **s)
                        && o.start_byte <= s.start_byte
                        && o.end_byte >= s.end_byte
                        && (o.start_byte, o.end_byte) != (s.start_byte, s.end_byte)
                })
            })
            .map(|s| s.qualified())
            .collect();
        return join_labels(&outer);
    }
    symbols
        .iter()
        .filter(|s| s.start_line < first && s.end_line >= first)
        .min_by_key(|s| s.end_line - s.start_line)
        .map(Symbol::qualified)
        .unwrap_or_default()
}
