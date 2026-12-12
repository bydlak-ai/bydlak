//! Query classification and reciprocal rank fusion.
//!
//! Ported from Semble v0.9.1 (`semble/search.py` and the query
//! classification in `semble/ranking/boosting.py`), Copyright (c) 2026
//! Thomas van Dongen, MIT licence; see THIRD_PARTY_NOTICES.md.

use std::collections::HashMap;
use std::sync::OnceLock;

use regex::Regex;

use super::{Corpus, Scores, Why};

/// Semble's `_RRF_K`.
pub const RRF_K: f32 = 60.0;

/// Lean lexical for exact keyword matching (`_ALPHA_SYMBOL`).
pub const ALPHA_SYMBOL: f32 = 0.3;
/// Balanced semantic and lexical (`_ALPHA_NL`).
pub const ALPHA_NL: f32 = 0.5;

/// Symbol-lookup queries: namespace-qualified, leading underscore, or
/// containing an uppercase letter or underscore (`_SYMBOL_QUERY_RE`). Plain
/// lowercase words are natural language.
fn symbol_query_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(concat!(
            r"^(?:",
            r"[A-Za-z_][A-Za-z0-9_]*(?:(?:::|\\|->|\.)[A-Za-z_][A-Za-z0-9_]*)+",
            r"|_[A-Za-z0-9_]*",
            r"|[A-Za-z][A-Za-z0-9]*[A-Z_][A-Za-z0-9_]*",
            r"|[A-Z][A-Za-z0-9]*",
            r")$"
        ))
        .expect("symbol query pattern")
    })
}

/// Reports whether the query looks like a bare or qualified identifier.
pub fn is_symbol_query(query: &str) -> bool {
    symbol_query_re().is_match(query.trim())
}

/// The weight of the semantic signal (1 − alpha goes to lexical).
pub fn alpha(query: &str) -> f32 {
    if is_symbol_query(query) {
        ALPHA_SYMBOL
    } else {
        ALPHA_NL
    }
}

/// Turns scores ranked best first into 1 / (k + rank), rank from 1.
pub fn rrf(ranked: &[(u32, f32)]) -> HashMap<u32, (f32, usize)> {
    ranked
        .iter()
        .enumerate()
        .map(|(i, (id, _))| (*id, (1.0 / (RRF_K + (i + 1) as f32), i + 1)))
        .collect()
}

/// Sorts candidates best first, ties keeping their given order, and keeps
/// the top `k`.
pub fn top_k(mut scored: Vec<(u32, f32)>, k: usize) -> Vec<(u32, f32)> {
    scored.sort_by(|a, b| b.1.total_cmp(&a.1));
    scored.truncate(k);
    scored
}

/// Fuses dense and lexical candidates (each ranked best first) into
/// `alpha * rrf_dense + (1 − alpha) * rrf_lexical`, ordered by start line as
/// Semble orders them, and records each term in `why`.
pub fn fuse(
    dense: &[(u32, f32)],
    lexical: &[(u32, f32)],
    alpha: f32,
    corpus: &impl Corpus,
    why: &mut HashMap<u32, Why>,
) -> Scores {
    let d = rrf(dense);
    let l = rrf(lexical);
    let mut ids: Vec<u32> = d.keys().chain(l.keys()).copied().collect();
    ids.sort_unstable();
    ids.dedup();
    ids.sort_by(|a, b| {
        corpus
            .start_line(*a)
            .cmp(&corpus.start_line(*b))
            .then_with(|| corpus.path(*a).cmp(corpus.path(*b)))
            .then(a.cmp(b))
    });
    let raw_d: HashMap<u32, f32> = dense.iter().copied().collect();
    let raw_l: HashMap<u32, f32> = lexical.iter().copied().collect();
    let mut out = Scores::default();
    for id in ids {
        let (sd, rd) = d.get(&id).map_or((0.0, None), |(s, r)| (*s, Some(*r)));
        let (sl, rl) = l.get(&id).map_or((0.0, None), |(s, r)| (*s, Some(*r)));
        let w = why.entry(id).or_default();
        w.dense = raw_d.get(&id).copied();
        w.dense_rank = rd;
        w.lexical = raw_l.get(&id).copied();
        w.lexical_rank = rl;
        w.semantic_rrf = alpha * sd;
        w.lexical_rrf = (1.0 - alpha) * sl;
        out.set(id, w.semantic_rrf + w.lexical_rrf);
    }
    out.retain(|s| s != 0.0);
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn classifies_symbol_queries_like_semble() {
        for q in [
            "parseConfig",
            "Sinatra::Base",
            "os.path.join",
            "_private",
            "snake_case_name",
            "Client",
            "a->b",
            "App\\Http\\Kernel",
            "  RetryPolicy  ",
        ] {
            assert!(is_symbol_query(q), "{q} should be a symbol query");
        }
        for q in [
            "session",
            "where are retries configured",
            "parse config",
            "x y",
        ] {
            assert!(!is_symbol_query(q), "{q} should be natural language");
        }
        assert_eq!(alpha("parseConfig"), ALPHA_SYMBOL);
        assert_eq!(alpha("parse the config"), ALPHA_NL);
    }

    #[test]
    fn rrf_is_rank_based() {
        let r = rrf(&[(7, 0.9), (3, 0.1)]);
        assert_eq!(r[&7], (1.0 / 61.0, 1));
        assert_eq!(r[&3], (1.0 / 62.0, 2));
    }
}
