//! Ranking (KTD13, KTD17): RRF fusion of dense and lexical candidates,
//! Semble's reranking rules, and abstention.

pub mod abstain;
pub mod fuse;
pub mod rerank;

use std::collections::HashMap;

/// What the rankers need to know about a chunk.
pub trait Corpus {
    fn path(&self, id: u32) -> &str;
    fn content(&self, id: u32) -> &str;
    fn start_line(&self, id: u32) -> usize;
}

/// Scores keyed by chunk id that remember insertion order, like the Python
/// dicts Semble's rules iterate (ties resolve to the earlier entry).
#[derive(Debug, Clone, Default)]
pub struct Scores {
    order: Vec<u32>,
    map: HashMap<u32, f32>,
}

impl Scores {
    pub fn len(&self) -> usize {
        self.order.len()
    }

    pub fn is_empty(&self) -> bool {
        self.order.is_empty()
    }

    pub fn get(&self, id: u32) -> Option<f32> {
        self.map.get(&id).copied()
    }

    pub fn contains(&self, id: u32) -> bool {
        self.map.contains_key(&id)
    }

    /// Sets a score, appending the id if it is new.
    pub fn set(&mut self, id: u32, v: f32) {
        if self.map.insert(id, v).is_none() {
            self.order.push(id);
        }
    }

    pub fn add(&mut self, id: u32, delta: f32) {
        if let Some(v) = self.map.get_mut(&id) {
            *v += delta;
        }
    }

    pub fn ids(&self) -> &[u32] {
        &self.order
    }

    pub fn iter(&self) -> impl Iterator<Item = (u32, f32)> + '_ {
        self.order.iter().map(|id| (*id, self.map[id]))
    }

    pub fn max(&self) -> f32 {
        self.map.values().copied().fold(f32::NEG_INFINITY, f32::max)
    }

    /// Drops ids whose score fails `keep`, preserving order.
    pub fn retain(&mut self, mut keep: impl FnMut(f32) -> bool) {
        let map = &mut self.map;
        self.order.retain(|id| {
            let k = keep(map[id]);
            if !k {
                map.remove(id);
            }
            k
        });
    }
}

/// Why a hit ranked where it did: the score breakdown that goes to the UI,
/// never to the model (KTD13).
#[derive(Debug, Clone, Copy, Default, PartialEq)]
pub struct Why {
    /// Raw cosine similarity with the query, when a dense candidate.
    pub dense: Option<f32>,
    pub dense_rank: Option<usize>,
    /// Raw lexical score, when a lexical candidate.
    pub lexical: Option<f32>,
    pub lexical_rank: Option<usize>,
    /// The weighted RRF terms.
    pub semantic_rrf: f32,
    pub lexical_rrf: f32,
    pub file_boost: f32,
    pub definition_boost: f32,
    pub path_boost: f32,
    /// Multiplicative path penalty (1 when none).
    pub penalty: f32,
    /// Multiplicative same-file saturation decay (1 when none).
    pub saturation: f32,
}

/// The short reason tag shown with a hit.
pub fn reason(w: &Why) -> &'static str {
    if w.definition_boost > 0.0 {
        "symbol"
    } else if w.path_boost > 0.0 {
        "path"
    } else if w.lexical_rrf > w.semantic_rrf {
        "lexical"
    } else {
        "semantic"
    }
}
