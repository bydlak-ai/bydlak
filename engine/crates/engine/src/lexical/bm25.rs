//! Okapi BM25 with Lucene's idf, updated in place as chunks come and go.

use std::collections::{HashMap, HashSet};

use super::terms;

const K1: f32 = 1.5;
const B: f32 = 0.75;

#[derive(Default)]
pub struct Bm25 {
    vocab: HashMap<String, u32>,
    /// Per term id: document id → term frequency.
    postings: Vec<HashMap<u32, u32>>,
    /// Per document: its term ids and length in terms.
    docs: HashMap<u32, (Vec<u32>, u32)>,
    total_len: u64,
}

impl Bm25 {
    pub fn add(&mut self, docs: &[(u32, String)]) {
        for (id, text) in docs {
            self.remove(*id);
            let words = terms(text);
            let mut tf: HashMap<u32, u32> = HashMap::new();
            for w in &words {
                let next = self.vocab.len() as u32;
                let t = *self.vocab.entry(w.clone()).or_insert(next);
                if t as usize == self.postings.len() {
                    self.postings.push(HashMap::new());
                }
                *tf.entry(t).or_insert(0) += 1;
            }
            for (&t, &n) in &tf {
                self.postings[t as usize].insert(*id, n);
            }
            let len = words.len() as u32;
            self.total_len += u64::from(len);
            self.docs.insert(*id, (tf.into_keys().collect(), len));
        }
    }

    pub fn remove(&mut self, id: u32) {
        if let Some((ts, len)) = self.docs.remove(&id) {
            for t in ts {
                self.postings[t as usize].remove(&id);
            }
            self.total_len -= u64::from(len);
        }
    }

    /// The highest score any document could reach for `query`: every unique
    /// query term at its idf times the saturation limit (k1 + 1). Terms
    /// absent from the corpus count at the idf of an unseen term. Raw BM25
    /// scores grow with the number and rarity of query terms, so abstention
    /// compares a score with this, not with a fixed number.
    pub fn max_score(&self, query: &str) -> f32 {
        let n = self.docs.len() as f32;
        let unique: HashSet<String> = terms(query).into_iter().collect();
        unique
            .iter()
            .map(|t| {
                let df = self
                    .vocab
                    .get(t)
                    .map_or(0.0, |&id| self.postings[id as usize].len() as f32);
                (1.0 + (n - df + 0.5) / (df + 0.5)).ln() * (K1 + 1.0)
            })
            .sum()
    }

    pub fn scores(&self, query: &str) -> HashMap<u32, f32> {
        let mut out = HashMap::new();
        let n = self.docs.len() as f32;
        if n == 0.0 {
            return out;
        }
        let avgdl = (self.total_len as f32 / n).max(1.0);
        let unique: HashSet<String> = terms(query).into_iter().collect();
        for term in unique {
            let Some(&t) = self.vocab.get(&term) else {
                continue;
            };
            let posting = &self.postings[t as usize];
            let df = posting.len() as f32;
            if df == 0.0 {
                continue;
            }
            let idf = (1.0 + (n - df + 0.5) / (df + 0.5)).ln();
            for (&doc, &tf) in posting {
                let dl = self.docs.get(&doc).map_or(0, |d| d.1) as f32;
                let tf = tf as f32;
                let s = idf * tf * (K1 + 1.0) / (tf + K1 * (1.0 - B + B * dl / avgdl));
                *out.entry(doc).or_insert(0.0) += s;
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
    fn rare_terms_score_higher_and_removal_forgets() {
        let mut b = Bm25::default();
        b.add(&[
            (1, "retry the request with backoff".into()),
            (2, "the request handler".into()),
            (3, "the config parser".into()),
        ]);
        let s = b.scores("retry request");
        assert!(s[&1] > s[&2]);
        assert!(!s.contains_key(&3));
        let max = b.max_score("retry request");
        assert!(s[&1] < max && max > 0.0);
        b.remove(1);
        assert!(!b.scores("retry").contains_key(&1));
        assert!(b.scores("nothing here").is_empty());
    }
}
