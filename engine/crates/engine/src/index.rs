//! The in-memory index: files, chunks with embeddings, the lexical index and
//! symbols, and the retrieval pipeline over them (KTD17).

use std::collections::{BTreeMap, HashMap, HashSet};
use std::sync::Arc;

use crate::cache::{CachedChunk, CachedFile, Snapshot};
use crate::embed;
use crate::lang::Lang;
use crate::lexical::{self, Lexical, Mode};
use crate::outline::Symbol;
use crate::rank::abstain::{self, Floors};
use crate::rank::{Corpus, Why, fuse, rerank};

/// One indexed chunk.
#[derive(Debug, Clone)]
pub struct Chunk {
    pub path: Arc<str>,
    pub start_line: usize,
    pub end_line: usize,
    pub label: String,
    pub text: String,
    pub hash: u128,
    pub vec: Arc<[f32]>,
}

/// One indexed file.
#[derive(Debug, Clone)]
pub struct FileEntry {
    pub lang: Lang,
    pub mtime_ns: u64,
    pub size: u64,
    pub skipped_secrets: u32,
    pub chunks: Vec<u32>,
    pub symbols: Vec<Symbol>,
}

/// A file ready to go into the index: its chunks already embedded.
pub struct Prepared {
    pub path: String,
    pub lang: Lang,
    pub mtime_ns: u64,
    pub size: u64,
    pub skipped_secrets: u32,
    pub chunks: Vec<(CachedChunk, Arc<[f32]>)>,
    pub symbols: Vec<Symbol>,
}

/// A ranked hit.
#[derive(Debug, Clone)]
pub struct Hit {
    pub id: u32,
    pub path: Arc<str>,
    pub start_line: usize,
    pub end_line: usize,
    pub label: String,
    pub text: String,
    pub score: f32,
    pub reason: &'static str,
    pub why: Why,
}

/// The ranked hits of a query, or an abstention.
#[derive(Debug, Clone, Default)]
pub struct Outcome {
    pub hits: Vec<Hit>,
    pub abstained: bool,
    pub alpha: f32,
    pub symbol_query: bool,
    /// The best dense cosine and the best (normalized) lexical score among
    /// the hits, which abstention compares with the floors.
    pub top_dense: f32,
    pub top_lexical: f32,
    /// The floors abstention used, the dense one scaled to the chunks
    /// searched.
    pub floors: Floors,
}

pub struct Index {
    files: BTreeMap<String, FileEntry>,
    chunks: Vec<Option<Chunk>>,
    free: Vec<u32>,
    lexical: Lexical,
}

impl Corpus for Index {
    fn path(&self, id: u32) -> &str {
        self.chunk(id).map_or("", |c| &c.path)
    }
    fn content(&self, id: u32) -> &str {
        self.chunk(id).map_or("", |c| &c.text)
    }
    fn start_line(&self, id: u32) -> usize {
        self.chunk(id).map_or(0, |c| c.start_line)
    }
}

/// The query's words and identifier parts, lowercased, without stopwords:
/// what a chunk must contain for its lexical score to count as evidence.
/// Shimmer also matches subword pieces, which made-up words share with
/// unrelated text.
fn query_words(query: &str) -> HashSet<String> {
    lexical::terms(query)
        .into_iter()
        .filter(|t| !rerank::STOPWORDS.contains(&t.as_str()))
        .collect()
}

/// Reports whether `path` is `prefix` or inside it. An empty prefix or `.`
/// matches everything.
pub fn under(path: &str, prefix: &str) -> bool {
    let prefix = prefix.trim_end_matches('/');
    prefix.is_empty()
        || prefix == "."
        || path == prefix
        || (path.starts_with(prefix) && path.as_bytes().get(prefix.len()) == Some(&b'/'))
}

impl Index {
    pub fn new(mode: Mode) -> Self {
        Index {
            files: BTreeMap::new(),
            chunks: Vec::new(),
            free: Vec::new(),
            lexical: Lexical::new(mode),
        }
    }

    pub fn mode(&self) -> Mode {
        self.lexical.mode()
    }

    pub fn chunk(&self, id: u32) -> Option<&Chunk> {
        self.chunks.get(id as usize).and_then(Option::as_ref)
    }

    pub fn files(&self) -> &BTreeMap<String, FileEntry> {
        &self.files
    }

    pub fn file(&self, path: &str) -> Option<&FileEntry> {
        self.files.get(path)
    }

    pub fn file_count(&self) -> usize {
        self.files.len()
    }

    pub fn chunk_count(&self) -> usize {
        self.chunks.len() - self.free.len()
    }

    /// Every embedding in the index, by content hash.
    pub fn vectors(&self) -> HashMap<u128, Arc<[f32]>> {
        self.chunks
            .iter()
            .flatten()
            .map(|c| (c.hash, Arc::clone(&c.vec)))
            .collect()
    }

    /// Removes a file and its chunks.
    pub fn remove(&mut self, path: &str) -> bool {
        let Some(f) = self.files.remove(path) else {
            return false;
        };
        for id in f.chunks {
            self.lexical.remove(id);
            self.chunks[id as usize] = None;
            self.free.push(id);
        }
        true
    }

    /// Adds or replaces files.
    pub fn insert(&mut self, batch: Vec<Prepared>) {
        let mut lex = Vec::new();
        for p in batch {
            self.remove(&p.path);
            let path: Arc<str> = Arc::from(p.path.as_str());
            let mut ids = Vec::with_capacity(p.chunks.len());
            for (c, vec) in p.chunks {
                let id = match self.free.pop() {
                    Some(id) => id,
                    None => {
                        self.chunks.push(None);
                        (self.chunks.len() - 1) as u32
                    }
                };
                lex.push((id, lexical::enrich(&path, &c.text)));
                self.chunks[id as usize] = Some(Chunk {
                    path: Arc::clone(&path),
                    start_line: c.start_line,
                    end_line: c.end_line,
                    label: c.label,
                    text: c.text,
                    hash: c.hash,
                    vec,
                });
                ids.push(id);
            }
            self.files.insert(
                p.path,
                FileEntry {
                    lang: p.lang,
                    mtime_ns: p.mtime_ns,
                    size: p.size,
                    skipped_secrets: p.skipped_secrets,
                    chunks: ids,
                    symbols: p.symbols,
                },
            );
        }
        self.lexical.add(&lex);
    }

    /// The live chunk ids under `prefix`, in path then chunk order.
    pub fn selection(&self, prefix: Option<&str>) -> Vec<u32> {
        self.files
            .iter()
            .filter(|(p, _)| prefix.is_none_or(|pre| under(p, pre)))
            .flat_map(|(_, f)| f.chunks.iter().copied())
            .collect()
    }

    /// Runs Semble's hybrid pipeline: dense and lexical candidates (5× the
    /// hits wanted), RRF fusion, reranking, then abstention on the top hit.
    pub fn search(
        &self,
        query: &str,
        qvec: &[f32],
        top_k: usize,
        prefix: Option<&str>,
        floors: Floors,
    ) -> Outcome {
        let alpha = fuse::alpha(query);
        let mut out = Outcome {
            alpha,
            symbol_query: fuse::is_symbol_query(query),
            ..Outcome::default()
        };
        let all = self.selection(prefix);
        if all.is_empty() || query.trim().is_empty() || top_k == 0 {
            return out;
        }
        let candidates = top_k * 5;
        let dense: Vec<(u32, f32)> = all
            .iter()
            .filter_map(|&id| self.chunk(id).map(|c| (id, embed::dot(qvec, &c.vec))))
            .collect();
        let dense = fuse::top_k(dense, candidates);
        let lex_all = self.lexical.scores(query);
        let lexical: Vec<(u32, f32)> = all
            .iter()
            .filter_map(|id| lex_all.get(id).map(|s| (*id, *s)))
            .collect();
        let lexical = fuse::top_k(lexical, candidates);

        let mut why: HashMap<u32, Why> = HashMap::new();
        let mut scores = fuse::fuse(&dense, &lexical, alpha, self, &mut why);
        rerank::boost_multi_chunk_files(&mut scores, self, &mut why);
        rerank::apply_query_boost(&mut scores, query, &all, self, &mut why);
        let ranked = rerank::rerank_topk(&scores, top_k, alpha < 1.0, self, &mut why);

        for (id, score) in ranked {
            let Some(c) = self.chunk(id) else { continue };
            let mut w = why.get(&id).copied().unwrap_or_default();
            // Raw signals for every hit, candidates or not.
            w.dense = Some(embed::dot(qvec, &c.vec));
            w.lexical = Some(lex_all.get(&id).copied().unwrap_or(0.0));
            out.hits.push(Hit {
                id,
                path: Arc::clone(&c.path),
                start_line: c.start_line,
                end_line: c.end_line,
                label: c.label.clone(),
                text: c.text.clone(),
                score,
                reason: crate::rank::reason(&w),
                why: w,
            });
        }
        // Abstention looks at the hits returned: their highest raw cosine,
        // and their highest lexical score (normalized for BM25) among those
        // that contain a whole query word. A candidate the reranker pushed
        // out of the hits (a test file, say) is not evidence for them.
        out.top_dense = out
            .hits
            .iter()
            .filter_map(|h| h.why.dense)
            .fold(0.0, f32::max);
        let words = query_words(query);
        out.top_lexical = out
            .hits
            .iter()
            .filter(|h| self.has_word(h.id, &words))
            .filter_map(|h| h.why.lexical)
            .fold(0.0, f32::max)
            / self.lexical.normalizer(query);
        out.floors = floors.for_chunks(all.len());
        let defines = out
            .hits
            .first()
            .is_some_and(|h| h.why.definition_boost > 0.0);
        // A top hit that defines the queried symbol is an exact match,
        // whatever the scores.
        out.abstained = out.hits.is_empty()
            || (!defines && abstain::abstain(out.top_dense, out.top_lexical, out.floors));
        out
    }

    /// Reports whether a chunk's lexical text (content and path words)
    /// contains one of `words`.
    fn has_word(&self, id: u32, words: &HashSet<String>) -> bool {
        self.chunk(id).is_some_and(|c| {
            lexical::terms(&lexical::enrich(&c.path, &c.text))
                .iter()
                .any(|t| words.contains(t))
        })
    }

    /// The index as a cache snapshot.
    pub fn snapshot(&self) -> Snapshot {
        let mut vectors: HashMap<u128, Arc<[f32]>> = HashMap::new();
        let files = self
            .files
            .iter()
            .map(|(path, f)| CachedFile {
                path: path.clone(),
                lang: f.lang.name().to_string(),
                mtime_ns: f.mtime_ns,
                size: f.size,
                skipped_secrets: f.skipped_secrets,
                chunks: f
                    .chunks
                    .iter()
                    .filter_map(|id| self.chunk(*id))
                    .map(|c| {
                        vectors.entry(c.hash).or_insert_with(|| Arc::clone(&c.vec));
                        CachedChunk {
                            start_line: c.start_line,
                            end_line: c.end_line,
                            label: c.label.clone(),
                            text: c.text.clone(),
                            hash: c.hash,
                        }
                    })
                    .collect(),
                symbols: f.symbols.clone(),
            })
            .collect();
        let mut vectors: Vec<(u128, Vec<f32>)> =
            vectors.into_iter().map(|(h, v)| (h, v.to_vec())).collect();
        vectors.sort_by_key(|v| v.0);
        Snapshot {
            files,
            dim: embed::dim(),
            vectors,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn under_matches_files_and_directories() {
        assert!(under("a/b.go", "a"));
        assert!(under("a/b.go", "a/"));
        assert!(under("a/b.go", "a/b.go"));
        assert!(!under("ab/c.go", "a"));
        assert!(under("x", ""));
        assert!(under("x", "."));
    }
}
