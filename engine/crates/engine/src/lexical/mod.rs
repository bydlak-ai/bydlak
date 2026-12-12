//! Lexical search (KTD17): BM25, the default, or Shimmer, behind a switch.
//!
//! Both score the chunk text enriched with its path, as Semble's
//! `enrich_for_sparse` does, and return only positive scores.
//!
//! `split_identifier` and `enrich` are ported from Semble v0.9.1
//! (`semble/tokens.py`, `semble/index/sparse.py`), Copyright (c) 2026 Thomas van Dongen,
//! MIT licence; see THIRD_PARTY_NOTICES.md.

pub mod bm25;
pub mod shimmer;

use std::collections::HashMap;
use std::path::Path;

use rayon::prelude::*;

pub use bm25::Bm25;
pub use shimmer::Shimmer;

/// Which lexical scorer the engine runs (`--lexical`).
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum Mode {
    #[default]
    Bm25,
    Shimmer,
}

impl Mode {
    pub fn parse(s: &str) -> Option<Mode> {
        match s {
            "bm25" => Some(Mode::Bm25),
            "shimmer" => Some(Mode::Shimmer),
            _ => None,
        }
    }

    pub fn name(self) -> &'static str {
        match self {
            Mode::Bm25 => "bm25",
            Mode::Shimmer => "shimmer",
        }
    }
}

/// A lexical index over chunk ids.
pub enum Lexical {
    Bm25(Bm25),
    Shimmer(Shimmer),
}

impl Lexical {
    pub fn new(mode: Mode) -> Self {
        match mode {
            Mode::Bm25 => Lexical::Bm25(Bm25::default()),
            Mode::Shimmer => Lexical::Shimmer(Shimmer::default()),
        }
    }

    pub fn mode(&self) -> Mode {
        match self {
            Lexical::Bm25(_) => Mode::Bm25,
            Lexical::Shimmer(_) => Mode::Shimmer,
        }
    }

    /// Indexes documents, given as (id, enriched text). Ids must be new.
    pub fn add(&mut self, docs: &[(u32, String)]) {
        match self {
            Lexical::Bm25(b) => b.add(docs),
            Lexical::Shimmer(s) => s.add(docs),
        }
    }

    /// Indexes documents prepared by [`prepare`], under `ids` in order.
    /// Ids must be new; a later duplicate replaces an earlier one. Only the
    /// merge into the vocabulary and postings happens here.
    pub fn add_prepared(&mut self, ids: &[u32], docs: Docs) {
        match (self, docs) {
            (Lexical::Bm25(b), Docs::Bm25(docs)) => {
                for (&id, d) in ids.iter().zip(docs) {
                    b.add_doc(id, d);
                }
            }
            (Lexical::Shimmer(s), Docs::Shimmer(Some(docs))) => {
                for (&id, d) in ids.iter().zip(docs) {
                    s.add_doc(id, d);
                }
            }
            // The model failed: as with `add`, nothing is indexed.
            (Lexical::Shimmer(_), Docs::Shimmer(None)) => {}
            (l, d) => debug_assert!(false, "{:?} docs for a {:?} index", d.mode(), l.mode()),
        }
    }

    pub fn remove(&mut self, id: u32) {
        match self {
            Lexical::Bm25(b) => b.remove(id),
            Lexical::Shimmer(s) => s.remove(id),
        }
    }

    /// What a raw score is divided by before abstention compares it with
    /// the lexical floor: the query's maximum attainable score for BM25,
    /// whose raw scores are not comparable across queries, and 1 for
    /// Shimmer, whose scores need no corpus statistics.
    pub fn normalizer(&self, query: &str) -> f32 {
        match self {
            Lexical::Bm25(b) => b.max_score(query).max(f32::MIN_POSITIVE),
            Lexical::Shimmer(_) => 1.0,
        }
    }

    /// Scores every document matching the query; only positive scores.
    pub fn scores(&self, query: &str) -> HashMap<u32, f32> {
        match self {
            Lexical::Bm25(b) => b.scores(query),
            Lexical::Shimmer(s) => s.scores(query),
        }
    }
}

/// Documents tokenized or encoded for one scorer, in insertion order, ready
/// for [`Lexical::add_prepared`].
pub enum Docs {
    Bm25(Vec<bm25::Doc>),
    /// `None` when the sparse model failed on the batch.
    Shimmer(Option<Vec<shimmer::Doc>>),
}

impl Docs {
    pub fn mode(&self) -> Mode {
        match self {
            Docs::Bm25(_) => Mode::Bm25,
            Docs::Shimmer(_) => Mode::Shimmer,
        }
    }
}

/// Prepares (enriched) texts for a `mode` index without touching it, so
/// the work can run before the index lock is taken. BM25 tokenizes each
/// text in parallel; Shimmer encodes them all in one model batch, as
/// [`Lexical::add`] would.
pub fn prepare(mode: Mode, texts: &[String]) -> Docs {
    match mode {
        Mode::Bm25 => Docs::Bm25(texts.par_iter().map(|t| bm25::Doc::new(t)).collect()),
        Mode::Shimmer => {
            let texts: Vec<&str> = texts.iter().map(String::as_str).collect();
            Docs::Shimmer(shimmer::encode(&texts))
        }
    }
}

/// The text the lexical index sees for a chunk: its content, its file stem
/// three times and its last three directory names (Semble's
/// `enrich_for_sparse`), so path words match.
pub fn enrich(path: &str, content: &str) -> String {
    let p = Path::new(path);
    let stem = stem(path);
    let dirs: Vec<&str> = p
        .parent()
        .map(|d| {
            d.components()
                .filter_map(|c| c.as_os_str().to_str())
                .filter(|c| *c != "." && *c != "/")
                .collect()
        })
        .unwrap_or_default();
    let tail = &dirs[dirs.len().saturating_sub(3)..];
    format!("{content} {stem} {stem} {stem} {}", tail.join(" "))
}

/// Python's `Path(path).stem`: the file name without its last suffix.
pub fn stem(path: &str) -> &str {
    let name = path.rsplit(['/', '\\']).next().unwrap_or(path);
    match name.rfind('.') {
        Some(i) if i > 0 && i < name.len() - 1 => &name[..i],
        _ => name,
    }
}

/// Splits camelCase and PascalCase as Semble's `_CAMEL_RE`
/// (`[A-Z]+(?=[A-Z][a-z])|[A-Z]?[a-z]+|[A-Z]+|[0-9]+`) does with `findall`.
/// ASCII classes only, as in the Python pattern.
pub fn camel_parts(token: &str) -> Vec<&str> {
    let b = token.as_bytes();
    let n = b.len();
    let mut out = Vec::new();
    let mut i = 0;
    while i < n {
        let c = b[i];
        if c.is_ascii_uppercase() {
            let mut j = i;
            while j < n && b[j].is_ascii_uppercase() {
                j += 1;
            }
            let run = j - i;
            let lower_next = j < n && b[j].is_ascii_lowercase();
            if run >= 2 && lower_next {
                // `[A-Z]+(?=[A-Z][a-z])`: the run minus its last letter.
                out.push(&token[i..j - 1]);
                i = j - 1;
            } else if run == 1 && lower_next {
                // `[A-Z]?[a-z]+`
                let mut k = j;
                while k < n && b[k].is_ascii_lowercase() {
                    k += 1;
                }
                out.push(&token[i..k]);
                i = k;
            } else {
                // `[A-Z]+`
                out.push(&token[i..j]);
                i = j;
            }
        } else if c.is_ascii_lowercase() {
            let mut k = i;
            while k < n && b[k].is_ascii_lowercase() {
                k += 1;
            }
            out.push(&token[i..k]);
            i = k;
        } else if c.is_ascii_digit() {
            let mut k = i;
            while k < n && b[k].is_ascii_digit() {
                k += 1;
            }
            out.push(&token[i..k]);
            i = k;
        } else {
            // Skip one whole character, which may be multi-byte.
            i += token[i..].chars().next().map_or(1, char::len_utf8);
        }
    }
    out
}

/// Semble's `split_identifier`: the lowercased token, then its snake_case or
/// camelCase parts when there are at least two.
pub fn split_identifier(token: &str) -> Vec<String> {
    let lower = token.to_lowercase();
    let parts: Vec<String> = if token.contains('_') {
        lower
            .split('_')
            .filter(|p| !p.is_empty())
            .map(str::to_string)
            .collect()
    } else {
        camel_parts(token)
            .into_iter()
            .map(str::to_lowercase)
            .collect()
    };
    if parts.len() >= 2 {
        let mut v = Vec::with_capacity(parts.len() + 1);
        v.push(lower);
        v.extend(parts);
        v
    } else {
        vec![lower]
    }
}

/// The BM25 terms of a text: every identifier-like word and its parts.
pub fn terms(text: &str) -> Vec<String> {
    let mut out = Vec::new();
    let mut start = None;
    for (i, c) in text.char_indices() {
        let word = c.is_alphanumeric() || c == '_';
        match (word, start) {
            (true, None) => start = Some(i),
            (false, Some(s)) => {
                out.extend(split_identifier(&text[s..i]));
                start = None;
            }
            _ => {}
        }
    }
    if let Some(s) = start {
        out.extend(split_identifier(&text[s..]));
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn split_identifier_matches_semble() {
        assert_eq!(
            split_identifier("HandlerStack"),
            ["handlerstack", "handler", "stack"]
        );
        assert_eq!(
            split_identifier("getHTTPResponse"),
            ["gethttpresponse", "get", "http", "response"]
        );
        assert_eq!(
            split_identifier("XMLParser"),
            ["xmlparser", "xml", "parser"]
        );
        assert_eq!(split_identifier("my_func"), ["my_func", "my", "func"]);
        assert_eq!(split_identifier("simple"), ["simple"]);
        assert_eq!(
            split_identifier("v2Config"),
            ["v2config", "v", "2", "config"]
        );
        assert_eq!(split_identifier("ABC"), ["abc"]);
    }

    #[test]
    fn enrich_appends_stem_and_dirs() {
        assert_eq!(enrich("a/b/c/d/retry.go", "x"), "x retry retry retry b c d");
        assert_eq!(enrich("main.rs", "x"), "x main main main ");
        assert_eq!(stem(".bashrc"), ".bashrc");
        assert_eq!(stem("config.d.ts"), "config.d");
    }

    #[test]
    fn terms_split_words_and_identifiers() {
        assert_eq!(
            terms("parseConfig(raw)"),
            ["parseconfig", "parse", "config", "raw"]
        );
    }
}
