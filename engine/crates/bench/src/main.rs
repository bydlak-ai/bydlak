//! `bydlak-bench`: the engine's evaluation runner (U15, KTD22). Dev-only; it
//! is never built into the Bydlak binary.
//!
//! - `rank` indexes a corpus and writes each query's ranked hits as JSON, in
//!   the shared format `benchmark/codeintel/score.py` reads for every system.
//! - `perf` measures cold and warm (cached) indexing, a no-change rescan,
//!   one-file re-reads, query latency and peak memory. Each phase runs in a
//!   child process (`phase`), so peak RSS is that phase's alone.
//!
//! Both take `--lexical bm25|shimmer` and `--chunk-bytes N`, the two settings
//! the dev-split comparison varies. Output is JSON on stdout or `--out`.
//! Exit codes: 0 done, 2 usage or I/O error.

use std::collections::HashMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode};
use std::time::Instant;

use bydlak_engine::chunk;
use bydlak_engine::embed;
use bydlak_engine::engine::{Engine, Options};
use bydlak_engine::lexical::Mode;
use serde_json::{Value, json};

mod rss;

const USAGE: &str = "usage:
  bydlak-bench rank --root DIR --queries FILE [--out FILE] [--top-k N]
                    [--lexical bm25|shimmer] [--chunk-bytes N]
  bydlak-bench perf --root DIR --queries FILE --work DIR [--out FILE]
                    [--lexical bm25|shimmer] [--chunk-bytes N] [--repeat N]
                    [--binary LABEL=PATH]...

FILE (--queries) is JSON: {\"queries\": [{\"id\": \"...\", \"query\": \"...\"}]}.
--work holds the disk cache between the cold and warm phases.";

struct Args {
    cmd: String,
    root: Option<PathBuf>,
    queries: Option<PathBuf>,
    out: Option<PathBuf>,
    work: Option<PathBuf>,
    top_k: usize,
    mode: Mode,
    chunk_bytes: usize,
    repeat: usize,
    binaries: Vec<(String, PathBuf)>,
    phase: Option<String>,
}

fn parse(argv: &[String]) -> Result<Args, String> {
    let cmd = argv.first().ok_or("missing command")?.clone();
    if !matches!(cmd.as_str(), "rank" | "perf" | "phase") {
        return Err(format!("unknown command {cmd:?}"));
    }
    let mut a = Args {
        cmd,
        root: None,
        queries: None,
        out: None,
        work: None,
        top_k: 50,
        mode: Mode::Bm25,
        chunk_bytes: chunk::TARGET,
        repeat: 5,
        binaries: Vec::new(),
        phase: None,
    };
    let mut it = argv[1..].iter();
    while let Some(flag) = it.next() {
        let mut val = || {
            it.next()
                .cloned()
                .ok_or_else(|| format!("{flag} needs a value"))
        };
        let num = |s: String| {
            s.parse::<usize>()
                .ok()
                .filter(|n| *n > 0)
                .ok_or_else(|| format!("{flag}: want a positive integer, got {s:?}"))
        };
        match flag.as_str() {
            "--root" => a.root = Some(val()?.into()),
            "--queries" => a.queries = Some(val()?.into()),
            "--out" => a.out = Some(val()?.into()),
            "--work" => a.work = Some(val()?.into()),
            "--top-k" => a.top_k = num(val()?)?,
            "--repeat" => a.repeat = num(val()?)?,
            "--chunk-bytes" => a.chunk_bytes = num(val()?)?,
            "--lexical" => {
                let v = val()?;
                a.mode = Mode::parse(&v).ok_or(format!("--lexical: bm25 or shimmer, got {v:?}"))?;
            }
            "--binary" => {
                let v = val()?;
                let (label, path) = v
                    .split_once('=')
                    .ok_or(format!("--binary wants LABEL=PATH, got {v:?}"))?;
                a.binaries.push((label.to_string(), path.into()));
            }
            "--phase" => a.phase = Some(val()?),
            _ => return Err(format!("unknown flag {flag:?}")),
        }
    }
    if a.root.is_none() || a.queries.is_none() {
        return Err("--root and --queries are required".into());
    }
    if a.cmd != "rank" && a.work.is_none() {
        return Err("--work is required".into());
    }
    Ok(a)
}

struct Query {
    id: String,
    text: String,
}

fn load_queries(path: &Path) -> Result<Vec<Query>, String> {
    let raw = fs::read_to_string(path).map_err(|e| format!("{}: {e}", path.display()))?;
    let v: Value = serde_json::from_str(&raw).map_err(|e| format!("{}: {e}", path.display()))?;
    let list = v["queries"]
        .as_array()
        .ok_or(format!("{}: no \"queries\" array", path.display()))?;
    list.iter()
        .map(|q| {
            Ok(Query {
                id: q["id"].as_str().ok_or("query without id")?.to_string(),
                text: q["query"].as_str().ok_or("query without text")?.to_string(),
            })
        })
        .collect()
}

fn config(a: &Args) -> Value {
    json!({
        "lexical": a.mode.name(),
        "chunk_bytes": a.chunk_bytes,
        "top_k": a.top_k,
        "dense_model": embed::DENSE_MODEL_ID,
        "engine_version": env!("CARGO_PKG_VERSION"),
    })
}

fn ms(t: Instant) -> f64 {
    (t.elapsed().as_secs_f64() * 1e6).round() / 1e3
}

fn open(a: &Args, cache: Option<PathBuf>) -> std::sync::Arc<Engine> {
    let mut o = Options::new(a.root.clone().unwrap_or_default());
    o.lexical = a.mode;
    o.cache = cache;
    Engine::open(o)
}

/// Indexes the corpus in memory and ranks every query.
fn rank(a: &Args) -> Result<Value, String> {
    let queries = load_queries(a.queries.as_deref().unwrap_or(Path::new("")))?;
    let t = Instant::now();
    embed::dim();
    let model_ms = ms(t);
    let e = open(a, None);
    let t = Instant::now();
    e.index_all();
    let index_ms = ms(t);
    let mut results = Vec::with_capacity(queries.len());
    for q in &queries {
        let t = Instant::now();
        let out = e.search_outcome(&q.text, a.top_k, None);
        let latency = ms(t);
        let hits: Vec<Value> = out
            .hits
            .iter()
            .map(|h| {
                json!({
                    "path": h.path.as_ref(),
                    "start_line": h.start_line,
                    "end_line": h.end_line,
                    "bytes": h.text.len(),
                    "score": h.score,
                })
            })
            .collect();
        results.push(json!({
            "id": q.id,
            "hits": hits,
            "abstained": out.abstained,
            "latency_ms": latency,
        }));
    }
    let status = e.status();
    Ok(json!({
        "system": format!("bydlak-engine/{}/{}", a.mode.name(), a.chunk_bytes),
        "config": config(a),
        "corpus": a.root,
        "index": {"model_load_ms": model_ms, "index_ms": index_ms,
                   "files": status["files"], "chunks": status["chunks"]},
        "results": results,
    }))
}

fn percentile(sorted: &[f64], p: f64) -> f64 {
    if sorted.is_empty() {
        return 0.0;
    }
    // Nearest rank.
    let rank = ((p / 100.0) * sorted.len() as f64).ceil().max(1.0) as usize;
    sorted[rank.min(sorted.len()) - 1]
}

/// One measured phase, run in a child process: `cold` indexes into an empty
/// cache, `warm` reopens that cache, rescans and answers the queries.
fn phase(a: &Args) -> Result<Value, String> {
    let queries = load_queries(a.queries.as_deref().unwrap_or(Path::new("")))?;
    let cache = a.work.clone().unwrap_or_default().join("cache");
    let which = a.phase.as_deref().unwrap_or("");
    let t = Instant::now();
    embed::dim();
    let model_ms = ms(t);
    let e = open(a, Some(cache));
    let t = Instant::now();
    e.index_all();
    let index_ms = ms(t);
    let status = e.status();
    let mut out = json!({
        "phase": which,
        "model_load_ms": model_ms,
        "index_ms": index_ms,
        "files": status["files"],
        "chunks": status["chunks"],
        "embedded": e.embedded(),
    });
    if which == "warm" {
        let t = Instant::now();
        e.scan();
        out["rescan_unchanged_ms"] = json!(ms(t));
        // Re-reading single files: chunking and lexical update; embeddings
        // of unchanged chunks are reused, so this is a lower bound for an edit.
        let files: Vec<String> = {
            let mut v = Vec::new();
            for q in queries.iter().take(1) {
                for h in e.search_outcome(&q.text, 20, None).hits {
                    if !v.contains(&h.path.to_string()) {
                        v.push(h.path.to_string());
                    }
                }
            }
            v.truncate(10);
            v
        };
        let mut reread = Vec::new();
        for f in &files {
            let t = Instant::now();
            e.changed(std::slice::from_ref(f));
            reread.push(ms(t));
        }
        reread.sort_by(f64::total_cmp);
        out["reread_file_ms_p50"] = json!(percentile(&reread, 50.0));
        out["reread_files"] = json!(reread.len());
        let mut lat = Vec::new();
        // One untimed pass warms the query path (model, caches).
        for q in &queries {
            e.search_outcome(&q.text, 10, None);
        }
        for _ in 0..a.repeat {
            for q in &queries {
                let t = Instant::now();
                e.search_outcome(&q.text, 10, None);
                lat.push(ms(t));
            }
        }
        lat.sort_by(f64::total_cmp);
        out["queries"] = json!(queries.len());
        out["query_samples"] = json!(lat.len());
        out["query_p50_ms"] = json!(percentile(&lat, 50.0));
        out["query_p95_ms"] = json!(percentile(&lat, 95.0));
    }
    out["max_rss_bytes"] = json!(rss::max_rss_bytes());
    Ok(out)
}

/// Runs one phase in a child with the parent's flags, minus `--out` and
/// `--binary`, and reads its JSON from stdout.
fn child(which: &str, argv: &[String]) -> Result<Value, String> {
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let mut args: Vec<String> = vec!["phase".into(), "--phase".into(), which.into()];
    let mut rest = argv[1..].iter();
    while let Some(f) = rest.next() {
        if f == "--out" || f == "--binary" {
            rest.next();
        } else {
            args.push(f.clone());
        }
    }
    let out = Command::new(exe)
        .args(&args)
        .output()
        .map_err(|e| format!("spawn {which}: {e}"))?;
    if !out.status.success() {
        return Err(format!(
            "{which} phase failed: {}",
            String::from_utf8_lossy(&out.stderr)
        ));
    }
    serde_json::from_slice(&out.stdout).map_err(|e| format!("{which} phase output: {e}"))
}

fn perf(a: &Args, argv: &[String]) -> Result<Value, String> {
    let work = a.work.clone().unwrap_or_default();
    let cache = work.join("cache");
    if cache.exists() {
        fs::remove_dir_all(&cache).map_err(|e| format!("{}: {e}", cache.display()))?;
    }
    fs::create_dir_all(&work).map_err(|e| format!("{}: {e}", work.display()))?;
    let cold = child("cold", argv)?;
    let warm = child("warm", argv)?;
    let mut binaries = HashMap::new();
    for (label, path) in &a.binaries {
        let size = fs::metadata(path)
            .map_err(|e| format!("{}: {e}", path.display()))?
            .len();
        binaries.insert(label.clone(), json!({"path": path, "bytes": size}));
    }
    Ok(json!({
        "kind": "engine-performance",
        "config": config(a),
        "corpus": a.root,
        "host": {"os": std::env::consts::OS, "arch": std::env::consts::ARCH,
                  "threads": std::thread::available_parallelism().map_or(0, |n| n.get())},
        "cold": cold,
        "warm": warm,
        "binaries": binaries,
    }))
}

fn main() -> ExitCode {
    let argv: Vec<String> = std::env::args().skip(1).collect();
    let a = match parse(&argv) {
        Ok(a) => a,
        Err(e) => {
            eprintln!("bydlak-bench: {e}\n{USAGE}");
            return ExitCode::from(2);
        }
    };
    chunk::set_target(a.chunk_bytes);
    let result = match a.cmd.as_str() {
        "rank" => rank(&a),
        "perf" => perf(&a, &argv),
        _ => phase(&a),
    };
    let v = match result {
        Ok(v) => v,
        Err(e) => {
            eprintln!("bydlak-bench: {e}");
            return ExitCode::from(2);
        }
    };
    let text = serde_json::to_string_pretty(&v).unwrap_or_default() + "\n";
    match &a.out {
        Some(p) => {
            if let Err(e) = fs::write(p, text) {
                eprintln!("bydlak-bench: {}: {e}", p.display());
                return ExitCode::from(2);
            }
        }
        None => print!("{text}"),
    }
    ExitCode::SUCCESS
}
