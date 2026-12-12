//! Shimmer learned sparse retrieval (minishlab/shimmer), as Semble v0.9.1
//! uses it: documents encoded with the model's own parameters and no length
//! limit, queries with a norm coefficient of 1.0, scores by dot product.

use std::collections::HashMap;

use model2vec_rs::sparse::DEFAULT_POOL_EXPONENT;

use crate::embed;

/// Semble's `_NORM_COEFFICIENT`, overriding the model's configured 2.0.
const QUERY_NORM_COEFFICIENT: f64 = 1.0;

#[derive(Default)]
pub struct Shimmer {
    /// Per token: document id → impact.
    postings: HashMap<u32, HashMap<u32, f32>>,
    docs: HashMap<u32, Vec<u32>>,
}

/// A document's sparse encoding, ready to merge into the index: its
/// (token, impact) pairs in the model's order. Built without the index, so
/// outside its lock.
pub type Doc = Vec<(u32, f32)>;

/// Encodes documents in one model call, as one batch. `None` when the
/// model fails, in which case nothing is indexed.
pub fn encode(texts: &[&str]) -> Option<Vec<Doc>> {
    if texts.is_empty() {
        return Some(Vec::new());
    }
    let model = embed::sparse();
    let cfg = model.config().copied();
    let (k1, length_exponent, pool_exponent) = cfg.map_or((0.2, 0.4, DEFAULT_POOL_EXPONENT), |c| {
        (c.k1, c.length_exponent, c.pool_exponent)
    });
    let rows = model
        .encode_document(texts, None, k1, length_exponent, pool_exponent)
        .ok()?;
    Some(
        (0..texts.len())
            .map(|i| {
                (rows.indptr[i]..rows.indptr[i + 1])
                    .map(|k| (rows.indices[k], rows.data[k]))
                    .collect()
            })
            .collect(),
    )
}

impl Shimmer {
    pub fn add(&mut self, docs: &[(u32, String)]) {
        let texts: Vec<&str> = docs.iter().map(|(_, t)| t.as_str()).collect();
        let Some(encoded) = encode(&texts) else {
            return;
        };
        for ((id, _), doc) in docs.iter().zip(encoded) {
            self.add_doc(*id, doc);
        }
    }

    /// Indexes an encoded document under `id`, replacing any it had.
    pub fn add_doc(&mut self, id: u32, doc: Doc) {
        self.remove(id);
        let mut tokens = Vec::with_capacity(doc.len());
        for (tok, impact) in doc {
            self.postings.entry(tok).or_default().insert(id, impact);
            tokens.push(tok);
        }
        self.docs.insert(id, tokens);
    }

    pub fn remove(&mut self, id: u32) {
        if let Some(tokens) = self.docs.remove(&id) {
            for t in tokens {
                if let Some(p) = self.postings.get_mut(&t) {
                    p.remove(&id);
                }
            }
        }
    }

    pub fn scores(&self, query: &str) -> HashMap<u32, f32> {
        let mut out = HashMap::new();
        let Ok(q) = embed::sparse().encode_query(&[query], None, QUERY_NORM_COEFFICIENT) else {
            return out;
        };
        for k in q.indptr[0]..q.indptr[1] {
            let Some(p) = self.postings.get(&q.indices[k]) else {
                continue;
            };
            let w = q.data[k];
            for (&doc, &impact) in p {
                *out.entry(doc).or_insert(0.0) += w * impact;
            }
        }
        out.retain(|_, s| *s > 0.0);
        out
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn matching_document_scores() {
        let mut s = Shimmer::default();
        s.add(&[
            (1, "retry the request with exponential backoff".into()),
            (2, "render the order table".into()),
        ]);
        let sc = s.scores("retry backoff");
        assert!(sc.get(&1).copied().unwrap_or(0.0) > sc.get(&2).copied().unwrap_or(0.0));
        s.remove(1);
        assert!(!s.scores("retry backoff").contains_key(&1));
    }
}
