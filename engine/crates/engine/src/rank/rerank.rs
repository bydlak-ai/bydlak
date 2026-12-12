//! Code-tuned reranking: query boosts, file coherence, path penalties and
//! same-file saturation.
//!
//! Ported rule by rule from Semble v0.9.1 (`semble/ranking/boosting.py` and
//! `semble/ranking/penalties.py`), Copyright (c) 2026 Thomas van Dongen, MIT
//! licence; see THIRD_PARTY_NOTICES.md. Each rule keeps Semble's constants
//! and names, and has its own test below. Python's lookbehind
//! `(?<=\s)` becomes a consumed `\s`, which matches the same chunks.

use std::borrow::Cow;
use std::collections::{HashMap, HashSet};
use std::path::Path;
use std::sync::OnceLock;

use regex::Regex;

use super::fuse::is_symbol_query;
use super::{Corpus, Scores, Why};
use crate::lexical::{split_identifier, stem};

/// `_EMBEDDED_STEM_MIN_LEN`: minimum stem length for prefix matching.
const EMBEDDED_STEM_MIN_LEN: usize = 4;
/// `_EMBEDDED_SYMBOL_BOOST_SCALE`: the symbol may be incidental to the query.
const EMBEDDED_SYMBOL_BOOST_SCALE: f32 = 0.5;
/// `_DEFINITION_BOOST_MULTIPLIER`.
const DEFINITION_BOOST_MULTIPLIER: f32 = 3.0;
/// `_STEM_BOOST_MULTIPLIER`.
const STEM_BOOST_MULTIPLIER: f32 = 1.0;
/// `_FILE_COHERENCE_BOOST_FRAC`.
const FILE_COHERENCE_BOOST_FRAC: f32 = 0.3;

/// `_DEFINITION_KEYWORDS`, matched case-sensitively.
const DEFINITION_KEYWORDS: &[&str] = &[
    "class",
    "module",
    "defmodule",
    "def",
    "interface",
    "struct",
    "enum",
    "trait",
    "type",
    "func",
    "function",
    "object",
    "abstract class",
    "data class",
    "fn",
    "fun",
    "package",
    "namespace",
    "protocol",
    "record",
    "typedef",
];

/// `_SQL_DEFINITION_KEYWORDS`, matched case-insensitively.
const SQL_DEFINITION_KEYWORDS: &[&str] = &[
    "CREATE TABLE",
    "CREATE VIEW",
    "CREATE PROCEDURE",
    "CREATE FUNCTION",
];

/// `_STOPWORDS`, left out of file-stem matching for natural-language queries.
pub(crate) const STOPWORDS: &[&str] = &[
    "a", "an", "and", "are", "as", "at", "be", "by", "do", "does", "for", "from", "has", "have",
    "how", "if", "in", "is", "it", "not", "of", "on", "or", "the", "to", "was", "what", "when",
    "where", "which", "who", "why", "with",
];

/// `_STRONG_PENALTY`: test files, compat shims, example and doc code.
const STRONG_PENALTY: f32 = 0.3;
/// `_MODERATE_PENALTY`: re-export and metadata files.
const MODERATE_PENALTY: f32 = 0.5;
/// `_MILD_PENALTY`: `.d.ts` declaration stubs.
const MILD_PENALTY: f32 = 0.7;
/// `_REEXPORT_FILENAMES`.
const REEXPORT_FILENAMES: &[&str] = &["__init__.py", "package-info.java"];
/// `_FILE_SATURATION_THRESHOLD`.
const FILE_SATURATION_THRESHOLD: usize = 1;
/// `_FILE_SATURATION_DECAY`.
const FILE_SATURATION_DECAY: f32 = 0.3;

fn re(cell: &'static OnceLock<Regex>, src: &str) -> &'static Regex {
    cell.get_or_init(|| Regex::new(src).expect("ranking pattern"))
}

/// `_EMBEDDED_SYMBOL_RE`: PascalCase or camelCase identifiers inside a
/// natural-language query; plain words and acronyms are left out.
fn embedded_symbol_re() -> &'static Regex {
    static R: OnceLock<Regex> = OnceLock::new();
    re(
        &R,
        r"\b(?:[A-Z][a-z][a-zA-Z0-9]*[A-Z][a-zA-Z0-9]*|[a-z][a-zA-Z0-9]*[A-Z][a-zA-Z0-9]+)\b",
    )
}

fn query_word_re() -> &'static Regex {
    static R: OnceLock<Regex> = OnceLock::new();
    re(&R, r"[a-zA-Z_][a-zA-Z0-9_]*")
}

fn test_file_re() -> &'static Regex {
    static R: OnceLock<Regex> = OnceLock::new();
    re(
        &R,
        concat!(
            r"(?:^|/)(?:",
            r"test_[^/]*\.py|[^/]*_test\.py",
            r"|[^/]*_test\.go",
            r"|[^/]*Tests?\.java",
            r"|[^/]*Test\.php",
            r"|[^/]*_spec\.rb|[^/]*_test\.rb",
            r"|[^/]*\.test\.[jt]sx?|[^/]*\.spec\.[jt]sx?",
            r"|[^/]*Tests?\.kt|[^/]*Spec\.kt",
            r"|[^/]*Tests?\.swift|[^/]*Spec\.swift",
            r"|[^/]*Tests?\.cs",
            r"|test_[^/]*\.cpp|[^/]*_test\.cpp|test_[^/]*\.c|[^/]*_test\.c",
            r"|[^/]*Spec\.scala|[^/]*Suite\.scala|[^/]*Test\.scala",
            r"|[^/]*_test\.dart|test_[^/]*\.dart",
            r"|[^/]*_spec\.lua|[^/]*_test\.lua|test_[^/]*\.lua",
            r"|test_helpers?[^/]*\.\w+",
            r")$"
        ),
    )
}

fn test_dir_re() -> &'static Regex {
    static R: OnceLock<Regex> = OnceLock::new();
    re(&R, r"(?:^|/)(?:tests?|__tests__|spec|testing)(?:/|$)")
}

fn compat_dir_re() -> &'static Regex {
    static R: OnceLock<Regex> = OnceLock::new();
    re(&R, r"(?:^|/)(?:compat|_compat|legacy)(?:/|$)")
}

fn examples_dir_re() -> &'static Regex {
    static R: OnceLock<Regex> = OnceLock::new();
    re(&R, r"(?:^|/)(?:_?examples?|docs?_src)(?:/|$)")
}

/// Rule: file coherence (`boost_multi_chunk_files`). Each file's best chunk
/// gains `max_score * 0.3` scaled by the file's share of the largest
/// per-file score sum, promoting files with several relevant chunks.
pub fn boost_multi_chunk_files(
    scores: &mut Scores,
    corpus: &impl Corpus,
    why: &mut HashMap<u32, Why>,
) {
    if scores.is_empty() {
        return;
    }
    let max_score = scores.max();
    if max_score == 0.0 {
        return;
    }
    let mut file_sum: Vec<(&str, f32, u32)> = Vec::new();
    let mut at: HashMap<&str, usize> = HashMap::new();
    for (id, score) in scores.iter() {
        let path = corpus.path(id);
        match at.get(path) {
            Some(&i) => {
                let e = &mut file_sum[i];
                e.1 += score;
                if score > scores.get(e.2).unwrap_or(f32::NEG_INFINITY) {
                    e.2 = id;
                }
            }
            None => {
                at.insert(path, file_sum.len());
                file_sum.push((path, score, id));
            }
        }
    }
    let max_file_sum = file_sum
        .iter()
        .map(|e| e.1)
        .fold(f32::NEG_INFINITY, f32::max);
    let unit = max_score * FILE_COHERENCE_BOOST_FRAC;
    let boosts: Vec<(u32, f32)> = file_sum
        .iter()
        .map(|(_, sum, best)| (*best, unit * sum / max_file_sum))
        .collect();
    for (id, b) in boosts {
        scores.add(id, b);
        why.entry(id).or_default().file_boost += b;
    }
}

/// Applies the query-type boosts (`apply_query_boost`): definition boosts
/// for symbol queries; path-word and embedded-identifier boosts for natural
/// language. `all` is every searchable chunk, in index order.
pub fn apply_query_boost(
    scores: &mut Scores,
    query: &str,
    all: &[u32],
    corpus: &impl Corpus,
    why: &mut HashMap<u32, Why>,
) {
    if scores.is_empty() {
        return;
    }
    let max_score = scores.max();
    if is_symbol_query(query) {
        boost_symbol_definitions(scores, query, max_score, all, corpus, why);
    } else {
        boost_stem_matches(scores, query, max_score, corpus, why);
        boost_embedded_symbols(scores, query, max_score, all, corpus, why);
    }
}

/// `_extract_symbol_name`: the last identifier of a qualified query.
pub fn extract_symbol_name(query: &str) -> &str {
    for sep in ["::", "\\", "->", "."] {
        if let Some(i) = query.rfind(sep) {
            return &query[i + sep.len()..];
        }
    }
    query.trim()
}

/// `_definition_pattern`: a definition keyword, then an optionally
/// namespace-qualified `name`, then a delimiter.
fn definition_patterns(name: &str) -> (Regex, Regex) {
    let escaped = regex::escape(name);
    let ns = r"(?:[A-Za-z_][A-Za-z0-9_]*(?:\.|::))*";
    let suffix = format!(r")\s+{ns}{escaped}(?:\s|[<({{:\[;]|$)");
    let body = |kws: &[&str]| {
        kws.iter()
            .map(|k| regex::escape(k))
            .collect::<Vec<_>>()
            .join("|")
    };
    let general = format!(r"(?m)(?:^|\s)(?:{}{suffix}", body(DEFINITION_KEYWORDS));
    let sql = format!(r"(?mi)(?:^|\s)(?:{}{suffix}", body(SQL_DEFINITION_KEYWORDS));
    (
        Regex::new(&general).expect("definition pattern"),
        Regex::new(&sql).expect("sql definition pattern"),
    )
}

/// Rule: `_chunk_defines_symbol`.
pub fn chunk_defines_symbol(content: &str, name: &str) -> bool {
    let (g, s) = definition_patterns(name);
    g.is_match(content) || s.is_match(content)
}

/// Rule: `_stem_matches`: exact, snake_case-normalized or plural.
pub fn stem_matches(stem: &str, name: &str) -> bool {
    let norm = without_underscores(stem);
    stem == name
        || norm == name
        || stem.trim_end_matches('s') == name
        || norm.trim_end_matches('s') == name
}

/// `s` with every `_` removed, allocating only when there is one.
fn without_underscores(s: &str) -> Cow<'_, str> {
    if s.contains('_') {
        Cow::Owned(s.replace('_', ""))
    } else {
        Cow::Borrowed(s)
    }
}

fn file_stem(path: &str) -> String {
    stem(path).to_lowercase()
}

struct Defs {
    names: Vec<String>,
    patterns: Vec<(Regex, Regex)>,
}

impl Defs {
    fn new(names: Vec<String>) -> Self {
        let patterns = names.iter().map(|n| definition_patterns(n)).collect();
        Defs { names, patterns }
    }

    /// `_definition_tier`: the boost for a chunk defining one of the names,
    /// 1.5× when its file stem matches a name.
    fn tier(&self, path: &str, content: &str, unit: f32) -> f32 {
        if !self
            .patterns
            .iter()
            .any(|(g, s)| g.is_match(content) || s.is_match(content))
        {
            return 0.0;
        }
        let stem = file_stem(path);
        if self
            .names
            .iter()
            .any(|n| stem_matches(&stem, &n.to_lowercase()))
        {
            unit * 1.5
        } else {
            unit
        }
    }
}

/// `_boost_definitions`: boosts candidates that define a name, then adds
/// non-candidates in files whose stem passes `stem_ok`.
fn boost_definitions(
    scores: &mut Scores,
    defs: &Defs,
    unit: f32,
    all: &[u32],
    corpus: &impl Corpus,
    why: &mut HashMap<u32, Why>,
    stem_ok: impl Fn(&str) -> bool,
) {
    let candidates: Vec<u32> = scores.ids().to_vec();
    for id in candidates {
        let t = defs.tier(corpus.path(id), corpus.content(id), unit);
        if t != 0.0 {
            scores.add(id, t);
            why.entry(id).or_default().definition_boost += t;
        }
    }
    // `all` is grouped by path, so the stem test runs once per file.
    let mut last: Option<(&str, bool)> = None;
    for &id in all {
        let path = corpus.path(id);
        let ok = match last {
            Some((p, ok)) if p == path => ok,
            _ => {
                let ok = stem_ok(&file_stem(path));
                last = Some((path, ok));
                ok
            }
        };
        if !ok || scores.contains(id) {
            continue;
        }
        let t = defs.tier(corpus.path(id), corpus.content(id), unit);
        if t != 0.0 {
            scores.set(id, t);
            why.entry(id).or_default().definition_boost += t;
        }
    }
}

/// Rule: `_boost_symbol_definitions`, 3× the top score for chunks defining
/// the queried symbol.
fn boost_symbol_definitions(
    scores: &mut Scores,
    query: &str,
    max_score: f32,
    all: &[u32],
    corpus: &impl Corpus,
    why: &mut HashMap<u32, Why>,
) {
    let symbol = extract_symbol_name(query).to_string();
    let mut names = vec![symbol.clone()];
    if symbol != query.trim() {
        names.push(query.trim().to_string());
    }
    let unit = max_score * DEFINITION_BOOST_MULTIPLIER;
    let lower = symbol.to_lowercase();
    boost_definitions(scores, &Defs::new(names), unit, all, corpus, why, |stem| {
        stem_matches(stem, &lower)
    });
}

/// Rule: `_boost_embedded_symbols`, half-strength definition boosts for
/// camelCase or PascalCase identifiers inside a natural-language query.
fn boost_embedded_symbols(
    scores: &mut Scores,
    query: &str,
    max_score: f32,
    all: &[u32],
    corpus: &impl Corpus,
    why: &mut HashMap<u32, Why>,
) {
    let mut names: Vec<String> = Vec::new();
    for m in embedded_symbol_re().find_iter(query) {
        if !names.iter().any(|n| n == m.as_str()) {
            names.push(m.as_str().to_string());
        }
    }
    if names.is_empty() {
        return;
    }
    let unit = max_score * DEFINITION_BOOST_MULTIPLIER * EMBEDDED_SYMBOL_BOOST_SCALE;
    let lowers: Vec<String> = names.iter().map(|n| n.to_lowercase()).collect();
    let stem_ok = |stem: &str| {
        let norm = without_underscores(stem);
        lowers.iter().any(|s| {
            stem == s
                || norm == *s
                || (stem.len() >= EMBEDDED_STEM_MIN_LEN && s.starts_with(stem))
                || (norm.len() >= EMBEDDED_STEM_MIN_LEN && s.starts_with(&*norm))
        })
    };
    boost_definitions(scores, &Defs::new(names), unit, all, corpus, why, stem_ok);
}

/// `_count_keyword_matches`: keywords equal to a path part, or sharing a
/// prefix of at least three characters with one.
pub fn count_keyword_matches(keywords: &HashSet<String>, parts: &HashSet<String>) -> usize {
    let mut n = 0;
    for k in keywords {
        if parts.contains(k) {
            n += 1;
            continue;
        }
        for p in parts {
            let (short, long) = if k.len() <= p.len() { (k, p) } else { (p, k) };
            if short.len() >= 3 && long.starts_with(short.as_str()) {
                n += 1;
                break;
            }
        }
    }
    n
}

/// Rule: `_boost_stem_matches`, for natural-language queries whose words
/// match a candidate's file stem or parent directory name.
fn boost_stem_matches(
    scores: &mut Scores,
    query: &str,
    max_score: f32,
    corpus: &impl Corpus,
    why: &mut HashMap<u32, Why>,
) {
    let keywords: HashSet<String> = query_word_re()
        .find_iter(query)
        .map(|m| m.as_str())
        .filter(|w| w.len() > 2)
        .map(str::to_lowercase)
        .filter(|w| !STOPWORDS.contains(&w.as_str()))
        .collect();
    if keywords.is_empty() {
        return;
    }
    let boost = max_score * STEM_BOOST_MULTIPLIER;
    let mut parts_of: HashMap<String, HashSet<String>> = HashMap::new();
    let candidates: Vec<u32> = scores.ids().to_vec();
    for id in candidates {
        let path = corpus.path(id);
        let parts = parts_of.entry(path.to_string()).or_insert_with(|| {
            let mut parts: HashSet<String> = split_identifier(stem(path)).into_iter().collect();
            if let Some(parent) = Path::new(path)
                .parent()
                .and_then(|p| p.file_name())
                .and_then(|n| n.to_str())
                && !matches!(parent, "" | "." | "/" | "..")
            {
                parts.extend(split_identifier(parent));
            }
            parts
        });
        let n = count_keyword_matches(&keywords, parts);
        if n > 0 {
            let ratio = n as f32 / keywords.len() as f32;
            if ratio >= 0.10 {
                scores.add(id, boost * ratio);
                why.entry(id).or_default().path_boost += boost * ratio;
            }
        }
    }
}

/// Rule: `_file_path_penalty`, the product of every matching path penalty.
pub fn file_path_penalty(path: &str) -> f32 {
    let p = path.replace('\\', "/");
    let mut penalty = 1.0;
    if test_file_re().is_match(&p) || test_dir_re().is_match(&p) {
        penalty *= STRONG_PENALTY;
    }
    let name = p.rsplit('/').next().unwrap_or(&p);
    if REEXPORT_FILENAMES.contains(&name) {
        penalty *= MODERATE_PENALTY;
    }
    if compat_dir_re().is_match(&p) {
        penalty *= STRONG_PENALTY;
    }
    if examples_dir_re().is_match(&p) {
        penalty *= STRONG_PENALTY;
    }
    if p.ends_with(".d.ts") {
        penalty *= MILD_PENALTY;
    }
    penalty
}

/// Rule: `rerank_topk`, path penalties then a greedy pass that decays each
/// further chunk from an already-selected file by 0.3 per extra chunk.
pub fn rerank_topk(
    scores: &Scores,
    top_k: usize,
    penalise_paths: bool,
    corpus: &impl Corpus,
    why: &mut HashMap<u32, Why>,
) -> Vec<(u32, f32)> {
    if scores.is_empty() || top_k == 0 {
        return Vec::new();
    }
    let mut ranked: Vec<(u32, f32)> = scores
        .iter()
        .map(|(id, s)| {
            let pen = if penalise_paths {
                file_path_penalty(corpus.path(id))
            } else {
                1.0
            };
            why.entry(id).or_default().penalty = pen;
            (id, s * pen)
        })
        .collect();
    ranked.sort_by(|a, b| b.1.total_cmp(&a.1));

    let mut per_file: HashMap<&str, usize> = HashMap::new();
    let mut selected: Vec<(f32, u32)> = Vec::new();
    let mut min_selected = f32::INFINITY;
    for (id, pen_score) in ranked {
        if selected.len() >= top_k && pen_score <= min_selected {
            break;
        }
        let path = corpus.path(id);
        let already = per_file.get(path).copied().unwrap_or(0);
        let mut decay = 1.0;
        if already >= FILE_SATURATION_THRESHOLD {
            let excess = already - FILE_SATURATION_THRESHOLD + 1;
            decay = FILE_SATURATION_DECAY.powi(excess as i32);
        }
        why.entry(id).or_default().saturation = decay;
        selected.push((pen_score * decay, id));
        per_file.insert(path, already + 1);
        if selected.len() >= top_k {
            min_selected = selected.iter().map(|s| s.0).fold(f32::INFINITY, f32::min);
        }
    }
    selected.sort_by(|a, b| b.0.total_cmp(&a.0));
    selected.truncate(top_k);
    selected.into_iter().map(|(s, id)| (id, s)).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    struct C(Vec<(&'static str, usize, &'static str)>);

    impl Corpus for C {
        fn path(&self, id: u32) -> &str {
            self.0[id as usize].0
        }
        fn content(&self, id: u32) -> &str {
            self.0[id as usize].2
        }
        fn start_line(&self, id: u32) -> usize {
            self.0[id as usize].1
        }
    }

    fn scores(v: &[(u32, f32)]) -> Scores {
        let mut s = Scores::default();
        for (id, x) in v {
            s.set(*id, *x);
        }
        s
    }

    #[test]
    fn rule_file_coherence_boosts_best_chunk_of_each_file() {
        let c = C(vec![("a.go", 1, ""), ("a.go", 9, ""), ("b.go", 1, "")]);
        let mut s = scores(&[(0, 1.0), (1, 0.5), (2, 0.9)]);
        let mut why = HashMap::new();
        boost_multi_chunk_files(&mut s, &c, &mut why);
        // max 1.0 → unit 0.3; a.go sums 1.5 (the max), b.go 0.9.
        assert!((s.get(0).unwrap() - 1.3).abs() < 1e-6);
        assert_eq!(s.get(1), Some(0.5));
        assert!((s.get(2).unwrap() - (0.9 + 0.3 * 0.9 / 1.5)).abs() < 1e-6);
    }

    #[test]
    fn rule_extract_symbol_name() {
        assert_eq!(extract_symbol_name("Sinatra::Base"), "Base");
        assert_eq!(extract_symbol_name("Client"), "Client");
        assert_eq!(extract_symbol_name("a.b.c"), "c");
        assert_eq!(extract_symbol_name("x->y"), "y");
        assert_eq!(extract_symbol_name("App\\Kernel"), "Kernel");
    }

    #[test]
    fn rule_chunk_defines_symbol() {
        assert!(chunk_defines_symbol(
            "func parseConfig(raw string) {",
            "parseConfig"
        ));
        assert!(chunk_defines_symbol(
            "export function parseConfig(",
            "parseConfig"
        ));
        assert!(chunk_defines_symbol("  class Router:\n", "Router"));
        assert!(chunk_defines_symbol(
            "defmodule Phoenix.Router do",
            "Router"
        ));
        assert!(chunk_defines_symbol("pub struct Server<T> {", "Server"));
        assert!(chunk_defines_symbol("create table orders (", "orders"));
        // Case-sensitive keywords: "Class" is not a definition keyword.
        assert!(!chunk_defines_symbol("Class Router", "Router"));
        assert!(!chunk_defines_symbol("parseConfig(x)", "parseConfig"));
        assert!(!chunk_defines_symbol("func parseConfigs()", "parseConfig"));
    }

    #[test]
    fn rule_stem_matches() {
        assert!(stem_matches("router", "router"));
        assert!(stem_matches("rate_limiter", "ratelimiter"));
        assert!(stem_matches("handlers", "handler"));
        assert!(!stem_matches("retry", "router"));
    }

    #[test]
    fn rule_symbol_definitions_boost_and_add_stem_matched_non_candidates() {
        let c = C(vec![
            ("x/use.go", 1, "cfg := parseConfig(raw)"),
            ("x/other.go", 1, "func parseConfig(raw string) {"),
            ("x/parseconfig.go", 5, "func parseConfig(raw string) {"),
            ("x/unrelated.go", 1, "func parseConfig() {}"),
        ]);
        let mut s = scores(&[(0, 0.02), (1, 0.01)]);
        let mut why = HashMap::new();
        apply_query_boost(&mut s, "parseConfig", &[0, 1, 2, 3], &c, &mut why);
        assert_eq!(s.get(0), Some(0.02));
        // Candidate definition: +3 × max.
        assert!((s.get(1).unwrap() - (0.01 + 0.06)).abs() < 1e-6);
        // Non-candidate in a stem-matched file: 1.5 × the unit.
        assert!((s.get(2).unwrap() - 0.09).abs() < 1e-6);
        // Non-candidate whose stem does not match stays out.
        assert!(!s.contains(3));
        assert!(why[&2].definition_boost > 0.0);
    }

    #[test]
    fn rule_embedded_symbols_half_strength() {
        let c = C(vec![
            ("src/state.ts", 1, "export class StateManager {"),
            ("src/a.ts", 1, "const x = 1"),
        ]);
        let mut s = scores(&[(1, 0.1)]);
        let mut why = HashMap::new();
        apply_query_boost(&mut s, "how does StateManager work", &[0, 1], &c, &mut why);
        // The stem "state" (at least four characters) prefixes
        // "statemanager", so the non-candidate is scanned and added at the
        // half-strength unit; the tier is not 1.5× because "state" is not an
        // exact or plural match.
        assert!((s.get(0).unwrap() - 0.1 * 3.0 * 0.5).abs() < 1e-6);
    }

    #[test]
    fn rule_stem_matches_boost_natural_language() {
        let c = C(vec![
            ("server/retry.go", 1, ""),
            ("server/router.go", 1, ""),
        ]);
        let mut s = scores(&[(0, 0.1), (1, 0.1)]);
        let mut why = HashMap::new();
        apply_query_boost(
            &mut s,
            "where are retries configured",
            &[0, 1],
            &c,
            &mut why,
        );
        // Keywords {retries, configured}: Semble needs the shorter word to
        // prefix the longer, and "retry" does not prefix "retries".
        assert_eq!(s.get(0), Some(0.1));
        let mut s = scores(&[(0, 0.1), (1, 0.1)]);
        apply_query_boost(&mut s, "retry server", &[0, 1], &c, &mut why);
        // Both words match retry.go (stem and dir): ratio 1.
        assert!((s.get(0).unwrap() - 0.2).abs() < 1e-6);
        // router.go matches "server" only: ratio 0.5.
        assert!((s.get(1).unwrap() - 0.15).abs() < 1e-6);
    }

    #[test]
    fn rule_count_keyword_matches_prefix() {
        let k: HashSet<String> = ["dependency".into(), "graph".into()].into();
        let p: HashSet<String> = ["dependencies".into(), "graph".into()].into();
        // "dependency" vs "dependencies": neither prefixes the other.
        assert_eq!(count_keyword_matches(&k, &p), 1);
        let k: HashSet<String> = ["config".into()].into();
        let p: HashSet<String> = ["configuration".into()].into();
        assert_eq!(count_keyword_matches(&k, &p), 1);
    }

    #[test]
    fn rule_path_penalties() {
        assert_eq!(file_path_penalty("src/server.go"), 1.0);
        assert_eq!(file_path_penalty("src/server_test.go"), 0.3);
        assert_eq!(file_path_penalty("tests/helpers.py"), 0.3);
        assert_eq!(file_path_penalty("src/FooTest.java"), 0.3);
        assert_eq!(file_path_penalty("src/a.spec.tsx"), 0.3);
        assert_eq!(file_path_penalty("pkg/__init__.py"), 0.5);
        assert_eq!(file_path_penalty("legacy/pay.py"), 0.3);
        assert_eq!(file_path_penalty("examples/quick.py"), 0.3);
        assert_eq!(file_path_penalty("docs_src/x.py"), 0.3);
        assert!((file_path_penalty("src/types.d.ts") - 0.7).abs() < 1e-6);
        // Penalties multiply.
        assert!((file_path_penalty("tests/__init__.py") - 0.15).abs() < 1e-6);
        assert!((file_path_penalty("a\\b\\x_test.go") - 0.3).abs() < 1e-6);
    }

    #[test]
    fn rule_rerank_topk_saturation_and_penalties() {
        let c = C(vec![
            ("a.go", 1, ""),
            ("a.go", 9, ""),
            ("b_test.go", 1, ""),
            ("c.go", 1, ""),
        ]);
        let s = scores(&[(0, 1.0), (1, 0.9), (2, 0.95), (3, 0.5)]);
        let mut why = HashMap::new();
        let r = rerank_topk(&s, 3, true, &c, &mut why);
        // a.go#1 decays to 0.27; the test file to 0.285.
        assert_eq!(r[0], (0, 1.0));
        assert_eq!(r[1], (3, 0.5));
        assert_eq!(r[2].0, 2);
        assert!((why[&1].saturation - 0.3).abs() < 1e-6);
        let r = rerank_topk(&s, 2, false, &c, &mut why);
        assert_eq!(r.iter().map(|x| x.0).collect::<Vec<_>>(), vec![0, 2]);
    }
}
