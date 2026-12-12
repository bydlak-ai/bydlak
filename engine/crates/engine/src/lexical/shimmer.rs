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

impl Shimmer {
    pub fn add(&mut self, docs: &[(u32, String)]) {
        if docs.is_empty() {
            return;
        }
        let model = embed::sparse();
        let cfg = model.config().copied();
        let (k1, length_exponent, pool_exponent) = cfg
            .map_or((0.2, 0.4, DEFAULT_POOL_EXPONENT), |c| {
                (c.k1, c.length_exponent, c.pool_exponent)
            });
        let texts: Vec<&str> = docs.iter().map(|(_, t)| t.as_str()).collect();
        let Ok(rows) = model.encode_document(&texts, None, k1, length_exponent, pool_exponent)
        else {
            return;
        };
        for (i, (id, _)) in docs.iter().enumerate() {
            self.remove(*id);
            let (a, b) = (rows.indptr[i], rows.indptr[i + 1]);
            let mut tokens = Vec::with_capacity(b - a);
            for k in a..b {
                let tok = rows.indices[k];
                self.postings
                    .entry(tok)
                    .or_default()
                    .insert(*id, rows.data[k]);
                tokens.push(tok);
            }
            self.docs.insert(*id, tokens);
        }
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
