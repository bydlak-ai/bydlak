//! The in-memory index: files, chunks with embeddings, the lexical index and
//! symbols, and the retrieval pipeline over them (KTD17).

use std::collections::{BTreeMap, HashMap, HashSet};
use std::sync::Arc;

use rayon::prelude::*;

use crate::cache::{CachedChunk, CachedFile, Encoder, Snapshot};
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
    /// Files per language and the sum of their skipped secret chunks, kept
    /// up to date on insert and remove for `bydlak/status`.
    languages: HashMap<&'static str, usize>,
    skipped_secrets: u64,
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

/// The lexical documents of a batch's chunks (content enriched with the
/// path), in the order [`Index::insert_prepared`] adds them. Needs no index,
/// so it runs before the write lock is taken.
pub fn prepare_lexical(mode: Mode, batch: &[Prepared]) -> lexical::Docs {
    let texts: Vec<String> = batch
        .par_iter()
        .flat_map_iter(|p| {
            p.chunks
                .iter()
                .map(|(c, _)| lexical::enrich(&p.path, &c.text))
        })
        .collect();
    lexical::prepare(mode, &texts)
}

impl Index {
    pub fn new(mode: Mode) -> Self {
        Index {
            files: BTreeMap::new(),
            chunks: Vec::new(),
            free: Vec::new(),
            lexical: Lexical::new(mode),
            languages: HashMap::new(),
            skipped_secrets: 0,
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

    /// How many indexed files each language has.
    pub fn languages(&self) -> &HashMap<&'static str, usize> {
        &self.languages
    }

    /// The secret-looking chunks left out of the indexed files, in total.
    pub fn skipped_secrets(&self) -> u64 {
        self.skipped_secrets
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
        let lang = f.lang.name();
        if let Some(n) = self.languages.get_mut(lang) {
            *n -= 1;
            if *n == 0 {
                self.languages.remove(lang);
            }
        }
        self.skipped_secrets -= u64::from(f.skipped_secrets);
        for id in f.chunks {
            self.lexical.remove(id);
            self.chunks[id as usize] = None;
            self.free.push(id);
        }
        true
    }

    /// Adds or replaces files.
    pub fn insert(&mut self, batch: Vec<Prepared>) {
        let lex = prepare_lexical(self.mode(), &batch);
        self.insert_prepared(batch, lex);
    }

    /// Adds or replaces files whose lexical documents [`prepare_lexical`]
    /// built from the same batch, so only the merge runs here.
    pub fn insert_prepared(&mut self, batch: Vec<Prepared>, lex: lexical::Docs) {
        let mut ids_in_order = Vec::new();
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
                ids_in_order.push(id);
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
            *self.languages.entry(p.lang.name()).or_insert(0) += 1;
            self.skipped_secrets += u64::from(p.skipped_secrets);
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
        self.lexical.add_prepared(&ids_in_order, lex);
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

    /// The index's cache payload, encoded straight from the index: the
    /// bytes [`cache::encode`] writes for [`Index::snapshot`], without
    /// copying chunk texts and embeddings into a snapshot first. `dim` is
    /// the embedding dimension recorded and written.
    pub fn encode(&self, dim: usize) -> Encoder {
        let mut e = Encoder::new(self.files.len());
        // The first chunk with a content hash supplies its embedding.
        let mut vectors: HashMap<u128, &Arc<[f32]>> = HashMap::new();
        for (path, f) in &self.files {
            let live = f
                .chunks
                .iter()
                .filter(|id| self.chunk(**id).is_some())
                .count();
            e.file(
                path,
                f.lang.name(),
                f.mtime_ns,
                f.size,
                f.skipped_secrets,
                live,
            );
            for c in f.chunks.iter().filter_map(|id| self.chunk(*id)) {
                vectors.entry(c.hash).or_insert(&c.vec);
                e.chunk(c.start_line, c.end_line, &c.label, &c.text, c.hash);
            }
            e.symbols(&f.symbols);
        }
        let mut vectors: Vec<(u128, &Arc<[f32]>)> = vectors.into_iter().collect();
        vectors.sort_by_key(|v| v.0);
        e.vectors(dim, vectors.len());
        for (h, v) in vectors {
            e.vector(h, v);
        }
        e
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

    fn file(path: &str, lang: Lang, secrets: u32, chunks: &[(&str, f32)]) -> Prepared {
        Prepared {
            path: path.to_string(),
            lang,
            mtime_ns: 7,
            size: 42,
            skipped_secrets: secrets,
            chunks: chunks
                .iter()
                .enumerate()
                .map(|(i, (text, x))| {
                    (
                        CachedChunk {
                            start_line: i * 10 + 1,
                            end_line: i * 10 + 9,
                            label: format!("label {i}"),
                            text: text.to_string(),
                            hash: crate::cache::content_hash(text),
                        },
                        Arc::from(vec![*x; 4]),
                    )
                })
                .collect(),
            symbols: vec![
                Symbol {
                    name: "f".into(),
                    kind: "function".into(),
                    container: None,
                    start_line: 1,
                    end_line: 3,
                    start_byte: 0,
                    end_byte: 30,
                },
                Symbol {
                    name: "m".into(),
                    kind: "method".into(),
                    container: Some("S".into()),
                    start_line: 4,
                    end_line: 6,
                    start_byte: 31,
                    end_byte: 60,
                },
            ],
        }
    }

    fn sample() -> Index {
        let mut idx = Index::new(Mode::Bm25);
        idx.insert(vec![
            file(
                "b/two.go",
                Lang::Go,
                1,
                &[("func two() {}", 0.5), ("dup", 0.25)],
            ),
            file("a/one.rs", Lang::Rust, 0, &[("fn one() {}", 1.0)]),
            file("gone.go", Lang::Go, 3, &[("x", 2.0), ("y", 3.0)]),
        ]);
        // A removed file frees ids that the next insert reuses, and a
        // duplicate chunk keeps the first file's embedding.
        idx.remove("gone.go");
        idx.insert(vec![file(
            "c/three.go",
            Lang::Go,
            2,
            &[("dup", 9.0), ("func three() {}", 0.75)],
        )]);
        idx
    }

    #[test]
    fn direct_encoding_matches_the_snapshot_bytes() {
        let idx = sample();
        // Three dimensions of four: both paths truncate alike.
        let snap = Snapshot {
            dim: 3,
            ..idx.snapshot()
        };
        let old = crate::cache::encode_at(&snap, "model", "/root", 1234);
        let new = idx.encode(3).finish("model", "/root", 1234);
        assert_eq!(old, new);
        let back = crate::cache::decode(&new, "model").unwrap();
        assert_eq!(back.files.len(), 3);
        assert_eq!(back.vectors.len(), 4);
        let dup = crate::cache::content_hash("dup");
        let v = back.vectors.iter().find(|(h, _)| *h == dup).unwrap();
        assert_eq!(v.1, vec![0.25; 3]);
    }

    #[test]
    fn status_counts_follow_inserts_and_removals() {
        let mut idx = sample();
        let recount = |idx: &Index| {
            let mut langs: HashMap<&'static str, usize> = HashMap::new();
            let mut secrets = 0u64;
            for f in idx.files().values() {
                *langs.entry(f.lang.name()).or_insert(0) += 1;
                secrets += u64::from(f.skipped_secrets);
            }
            (langs, secrets)
        };
        let now = |idx: &Index| (idx.languages().clone(), idx.skipped_secrets());
        assert_eq!(now(&idx), recount(&idx));
        assert_eq!(idx.skipped_secrets(), 3);
        // Replacing a file swaps its counts.
        idx.insert(vec![file("a/one.rs", Lang::Go, 5, &[("fn one() {}", 1.0)])]);
        assert_eq!(now(&idx), recount(&idx));
        assert!(!idx.languages().contains_key("rust"));
        idx.remove("b/two.go");
        idx.remove("c/three.go");
        idx.remove("a/one.rs");
        assert!(idx.languages().is_empty());
        assert_eq!(idx.skipped_secrets(), 0);
    }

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
