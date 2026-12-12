//! Abstention (KTD13): "no confident match" instead of low-score hits.
//!
//! RRF scores only order hits: they reflect rank, not relevance. So the
//! engine looks at the raw signals instead and abstains when both the best
//! dense cosine similarity and the best lexical score among the hits it
//! would return fall below per-signal floors. A top hit that defines the
//! queried symbol never abstains.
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
//! Two corrections keep the floors valid on corpora larger and messier than
//! the parity one, whose 73 chunks are all clean source:
//!
//! - The dense floor grows with the number of chunks searched. The best of N
//!   cosines of an unrelated query is noise, and the maximum of N noise
//!   samples grows like `sd * sqrt(2 ln N)`: on this repository (about
//!   10,000 chunks) made-up queries reach 0.26 to 0.33, above the 0.29 floor,
//!   while their cosines' spread (sd 0.063 to 0.070) matches the parity
//!   corpus's (0.053 to 0.085). [`dense_floor`] adds that growth to the
//!   floor beyond the parity corpus's size, 0.385 at 10,000 chunks; real
//!   queries there start at 0.46.
//! - Lexical evidence needs a whole query word in the chunk. Shimmer splits
//!   an unknown word into subword pieces (`z ##z ##q ##xx` for a run of those
//!   letters) that SVG path data, minified code and font files are full of,
//!   so a made-up query scores 2.0, far above its floor, without matching
//!   any word.
//!
//! `tests/search.rs` checks the floors on two corpora they were not tuned
//! on. U15 re-checks them on the dev split.

use crate::lexical::Mode;

/// Per-signal floors for the top hit.
#[derive(Debug, Clone, Copy, Default, PartialEq)]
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

/// The number of chunks in the parity corpus, where the dense floor was
/// calibrated.
pub const REFERENCE_CHUNKS: usize = 73;

/// The spread (standard deviation) of an unrelated query's cosines with a
/// corpus's chunks: 0.053 to 0.085 on the parity corpus and this
/// repository.
const NOISE_SD: f32 = 0.07;

/// The dense floor for a search over `chunks` chunks: `base` up to the
/// parity corpus's size, then raised by the growth of the expected best
/// noise cosine, `NOISE_SD * sqrt(2 ln N)`.
pub fn dense_floor(base: f32, chunks: usize) -> f32 {
    let spread = |n: usize| (2.0 * (n.max(1) as f32).ln()).sqrt();
    base + NOISE_SD * (spread(chunks) - spread(REFERENCE_CHUNKS)).max(0.0)
}

impl Floors {
    /// The floors for a search over `chunks` chunks.
    pub fn for_chunks(self, chunks: usize) -> Floors {
        Floors {
            dense: dense_floor(self.dense, chunks),
            lexical: self.lexical,
        }
    }
}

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

    #[test]
    fn dense_floor_grows_with_the_corpus_beyond_the_reference() {
        assert_eq!(dense_floor(0.29, 5), 0.29);
        assert_eq!(dense_floor(0.29, REFERENCE_CHUNKS), 0.29);
        let big = dense_floor(0.29, 10_000);
        assert!((0.38..0.39).contains(&big), "{big}");
        assert!(dense_floor(0.29, 100_000) > big);
        assert_eq!(BM25_FLOORS.for_chunks(10_000).lexical, BM25_FLOORS.lexical);
    }
}
