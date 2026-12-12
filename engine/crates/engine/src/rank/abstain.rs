//! Abstention (KTD13): "no confident match" instead of low-score hits.
//!
//! RRF scores only order hits: they reflect rank, not relevance. So the
//! engine looks at the raw signals instead and abstains when both the best
//! dense cosine similarity and the best lexical score among the candidates
//! fall below per-signal floors. A top hit that defines the queried symbol
//! never abstains.
//!
//! The lexical signal is Shimmer's raw score, which needs no corpus
//! statistics. Raw BM25 is not comparable across queries (it grows with the
//! number and rarity of query terms: a stray "final" in Java code scores
//! higher than a real answer to a two-word query), so for BM25 the signal is
//! the top score as a fraction of the query's maximum attainable score.
//!
//! Calibrated on the parity corpus (`tests/parity/`, 32 answerable and 8
//! unanswerable queries), whose test prints every query's signals:
//!
//! - Dense: unanswerable queries reach at most 0.271; answerable ones that
//!   lack a strong lexical match start at 0.305. Floor 0.29.
//! - BM25 fraction: unanswerable queries reach at most 0.134, apart from
//!   "medieval castle architecture" (0.196, which matches the file name
//!   `architecture.md`); the weakest answerable query that needs this signal
//!   reaches 0.188. Floor 0.16, which misclassifies that one query.
//! - Shimmer: unanswerable at most 0.788, answerable from 0.985. Floor 0.88.
//!
//! `tests/search.rs` checks the floors on a corpus they were not tuned on.
//! U15 re-checks them on the dev split.

use crate::lexical::Mode;

/// Per-signal floors for the top hit.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Floors {
    /// The best raw cosine similarity of the query and a chunk.
    pub dense: f32,
    /// The best lexical score: Shimmer's raw score, or BM25's as a fraction
    /// of the query's maximum.
    pub lexical: f32,
}

/// Floors with BM25 as the lexical signal.
pub const BM25_FLOORS: Floors = Floors {
    dense: 0.29,
    lexical: 0.16,
};

/// Floors with Shimmer as the lexical signal.
pub const SHIMMER_FLOORS: Floors = Floors {
    dense: 0.29,
    lexical: 0.88,
};

pub fn floors(mode: Mode) -> Floors {
    match mode {
        Mode::Bm25 => BM25_FLOORS,
        Mode::Shimmer => SHIMMER_FLOORS,
    }
}

/// Reports whether the engine should abstain, given the best dense cosine
/// and the best lexical signal (0 when nothing matched lexically).
pub fn abstain(dense: f32, lexical: f32, f: Floors) -> bool {
    dense < f.dense && lexical < f.lexical
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn abstains_only_when_both_signals_are_weak() {
        let f = Floors {
            dense: 0.3,
            lexical: 4.0,
        };
        assert!(abstain(0.1, 0.0, f));
        assert!(!abstain(0.5, 0.0, f));
        assert!(!abstain(0.1, 9.0, f));
        assert!(!abstain(0.3, 0.0, f));
    }
}
