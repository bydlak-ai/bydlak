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

/// A document's terms, ready to merge into the index: each distinct term
/// with its frequency, in order of first occurrence, and the document's
/// length in terms. Built without the index, so outside its lock.
pub struct Doc {
    terms: Vec<(String, u32)>,
    len: u32,
}

impl Doc {
    pub fn new(text: &str) -> Doc {
        let words = terms(text);
        let len = words.len() as u32;
        let mut at: HashMap<String, usize> = HashMap::new();
        let mut terms: Vec<(String, u32)> = Vec::new();
        for w in words {
            match at.get(&w) {
                Some(&k) => terms[k].1 += 1,
                None => {
                    at.insert(w.clone(), terms.len());
                    terms.push((w, 1));
                }
            }
        }
        Doc { terms, len }
    }
}

impl Bm25 {
    pub fn add(&mut self, docs: &[(u32, String)]) {
        for (id, text) in docs {
            self.add_doc(*id, Doc::new(text));
        }
    }

    /// Indexes a prepared document under `id`, replacing any it had. Term
    /// ids are assigned in the document's first-occurrence order.
    pub fn add_doc(&mut self, id: u32, doc: Doc) {
        self.remove(id);
        let mut ids = Vec::with_capacity(doc.terms.len());
        for (w, n) in doc.terms {
            let t = match self.vocab.get(w.as_str()) {
                Some(&t) => t,
                None => {
                    let t = self.vocab.len() as u32;
                    self.vocab.insert(w, t);
                    self.postings.push(HashMap::new());
                    t
                }
            };
            self.postings[t as usize].insert(id, n);
            ids.push(t);
        }
        self.total_len += u64::from(doc.len);
        self.docs.insert(id, (ids, doc.len));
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
