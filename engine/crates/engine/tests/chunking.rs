//! Chunking, outlines, languages and filters (U8: R9–R12, R16).

use std::fs;
use std::path::{Path, PathBuf};

use bydlak_engine::chunk::{self, Chunk, TARGET};
use bydlak_engine::filter::{self, Skip};
use bydlak_engine::lang::{self, Lang};
use bydlak_engine::outline;
use bydlak_engine::walk;

fn fixture(name: &str) -> (Lang, String) {
    let path = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("tests/testdata")
        .join(name);
    let src = fs::read_to_string(&path).unwrap();
    (lang::detect(&path, &src), src)
}

fn chunks_of(name: &str) -> Vec<Chunk> {
    let (lang, src) = fixture(name);
    chunk::analyze(lang, &src).chunks
}

/// Chunks are contiguous, in order, and together hold every non-blank line
/// of the source exactly where it was.
fn assert_covers(src: &str, chunks: &[Chunk]) {
    let lines: Vec<&str> = src.lines().collect();
    let mut covered = vec![false; lines.len()];
    let mut prev_end = 0;
    for c in chunks {
        assert!(c.start_line > prev_end, "chunks overlap or go backwards");
        assert!(c.start_line <= c.end_line);
        let want = lines[c.start_line - 1..c.end_line].join("\n");
        assert_eq!(c.text, want, "chunk {}-{} text", c.start_line, c.end_line);
        for l in c.start_line..=c.end_line {
            covered[l - 1] = true;
        }
        prev_end = c.end_line;
    }
    for (i, line) in lines.iter().enumerate() {
        assert!(
            covered[i] || line.trim().is_empty(),
            "line {} lost: {line:?}",
            i + 1
        );
    }
}

// --- Outlines and symbols (R9) ---------------------------------------------

/// (kind, symbol path, start line, end line)
type Want = &'static [(&'static str, &'static str, usize, usize)];

fn check_outline(file: &str, lang: Lang, want: Want) {
    let (got_lang, src) = fixture(file);
    assert_eq!(got_lang, lang, "{file} language");
    let symbols = outline::outline(lang, &src);
    for (kind, path, start, end) in want {
        let found = symbols.iter().find(|s| s.qualified() == *path);
        let Some(s) = found else {
            panic!("{file}: no symbol {path} in {symbols:#?}");
        };
        assert_eq!(
            (s.kind.as_str(), s.start_line, s.end_line),
            (*kind, *start, *end),
            "{file}: {path}"
        );
        let name = path.rsplit('.').next().unwrap();
        let hits = outline::find_symbol(&symbols, name);
        assert!(
            hits.iter().any(|h| h.qualified() == *path),
            "{file}: find_symbol({name}) misses {path}"
        );
    }
    // Every chunk of a code file is labelled with a symbol path or nothing.
    let a = chunk::analyze(lang, &src);
    assert_covers(&src, &a.chunks);
}

#[test]
fn typescript_outline() {
    check_outline(
        "app.ts",
        Lang::TypeScript,
        &[
            ("interface", "Config", 3, 6),
            ("type", "Handler", 8, 8),
            ("enum", "Level", 10, 13),
            ("class", "Service", 15, 22),
            ("method", "Service.load", 18, 21),
            ("function", "createService", 24, 26),
        ],
    );
}

#[test]
fn tsx_outline() {
    check_outline(
        "widget.tsx",
        Lang::Tsx,
        &[
            ("interface", "Props", 3, 5),
            ("function", "Widget", 7, 9),
            ("function", "Badge", 11, 13),
        ],
    );
}

#[test]
fn javascript_and_jsx_outline() {
    check_outline(
        "util.js",
        Lang::JavaScript,
        &[
            ("class", "Cache", 3, 11),
            ("method", "Cache.get", 8, 10),
            ("function", "joinAll", 13, 15),
            ("function", "double", 17, 17),
        ],
    );
    check_outline(
        "button.jsx",
        Lang::JavaScript,
        &[("function", "Button", 1, 3)],
    );
}

#[test]
fn python_outline() {
    check_outline(
        "models.py",
        Lang::Python,
        &[
            ("class", "Item", 6, 12),
            ("method", "Item.__init__", 7, 9),
            ("method", "Item.discounted", 11, 12),
            ("function", "total", 15, 16),
        ],
    );
}

#[test]
fn java_outline() {
    check_outline(
        "Shop.java",
        Lang::Java,
        &[
            ("class", "Shop", 5, 15),
            ("method", "Shop.Shop", 8, 10),
            ("method", "Shop.count", 12, 14),
            ("interface", "Priced", 17, 19),
            ("enum", "Currency", 21, 24),
        ],
    );
}

#[test]
fn cpp_outline() {
    check_outline(
        "geometry.cpp",
        Lang::Cpp,
        &[
            ("module", "geo", 3, 27),
            ("struct", "geo.Point", 5, 8),
            ("class", "geo.Circle", 10, 17),
            ("method", "Circle.area", 19, 21),
            ("function", "geo.distance", 23, 25),
        ],
    );
}

#[test]
fn csharp_outline() {
    check_outline(
        "Inventory.cs",
        Lang::CSharp,
        &[
            ("module", "Store", 3, 29),
            ("interface", "Store.IStock", 5, 8),
            ("class", "Store.Inventory", 10, 23),
            ("method", "Store.Inventory.Add", 14, 17),
            ("method", "Store.Inventory.Count", 19, 22),
            ("struct", "Store.Slot", 25, 28),
        ],
    );
}

#[test]
fn go_outline() {
    check_outline(
        "server.go",
        Lang::Go,
        &[
            ("type", "Server", 9, 12),
            ("type", "Handler", 15, 17),
            ("function", "NewServer", 20, 22),
            ("method", "Server.Handle", 25, 28),
        ],
    );
}

#[test]
fn rust_outline() {
    check_outline(
        "store.rs",
        Lang::Rust,
        &[
            ("struct", "Store", 3, 5),
            ("enum", "Event", 7, 10),
            ("trait", "Backend", 12, 14),
            ("method", "Store.new", 17, 21),
            ("method", "Store.add", 23, 25),
            ("function", "summarize", 28, 30),
        ],
    );
}

// --- Code chunks (R9, KTD17) ------------------------------------------------

#[test]
fn go_chunks_follow_function_boundaries_and_split_long_functions() {
    let mut src = String::from(
        "package inv\n\nimport \"fmt\"\n\n// Store holds items.\ntype Store struct {\n\titems map[string]int\n}\n\n",
    );
    src.push_str("// Add records one item.\nfunc (s *Store) Add(name string) {\n");
    for i in 0..12 {
        src.push_str(&format!("\ts.items[name] += {i} // bump the count\n"));
    }
    src.push_str("}\n\n// Report prints everything.\nfunc Report(s *Store) {\n");
    for i in 0..80 {
        src.push_str(&format!("\tfmt.Println(\"line\", {i}, len(s.items))\n"));
    }
    src.push_str("}\n");
    let a = chunk::analyze(Lang::Go, &src);
    assert_covers(&src, &a.chunks);

    let add = a.symbols.iter().find(|s| s.name == "Add").unwrap();
    let report = a.symbols.iter().find(|s| s.name == "Report").unwrap();
    assert_eq!(add.qualified(), "Store.Add");

    // The method fits, so one chunk holds it whole, labelled with its path.
    let holder: Vec<&Chunk> = a
        .chunks
        .iter()
        .filter(|c| c.end_line >= add.start_line && c.start_line <= add.end_line)
        .collect();
    assert_eq!(holder.len(), 1, "method split: {holder:#?}");
    assert!(holder[0].label.contains("Store.Add"), "{}", holder[0].label);

    // A chunk boundary falls at Report's doc comment, not inside the method.
    assert!(
        a.chunks
            .iter()
            .any(|c| c.start_line == report.start_line - 1),
        "no chunk starts at Report: {:#?}",
        a.chunks
    );

    // The long function becomes contiguous sub-chunks, each within the
    // target (with line widening) and labelled with the function.
    let parts: Vec<&Chunk> = a
        .chunks
        .iter()
        .filter(|c| c.start_line >= report.start_line - 1)
        .collect();
    assert!(parts.len() >= 3, "{parts:#?}");
    for w in parts.windows(2) {
        assert_eq!(w[0].end_line + 1, w[1].start_line);
    }
    assert_eq!(parts.last().unwrap().end_line, report.end_line);
    for p in &parts {
        assert!(p.text.len() <= TARGET + 100, "{} bytes", p.text.len());
        assert_eq!(p.label, "Report");
    }
}

// --- Config chunks (R10) ----------------------------------------------------

/// Reports whether a label lists `base[i]`, alone or inside a range
/// `base[a..b]`.
fn label_has_item(label: &str, base: &str, i: usize) -> bool {
    label.split(", ").any(|part| {
        let Some(rest) = part.strip_prefix(base).and_then(|r| r.strip_prefix('[')) else {
            return false;
        };
        let rest = rest.trim_end_matches(']');
        match rest.split_once("..") {
            Some((a, b)) => {
                a.parse::<usize>().is_ok_and(|a| a <= i) && b.parse::<usize>().is_ok_and(|b| i <= b)
            }
            None => rest.parse() == Ok(i),
        }
    })
}

fn chunk_with<'a>(chunks: &'a [Chunk], needle: &str) -> &'a Chunk {
    chunks
        .iter()
        .find(|c| c.text.contains(needle))
        .unwrap_or_else(|| panic!("no chunk holds {needle:?}"))
}

#[test]
fn github_actions_yaml_is_labelled_by_job_and_step() {
    let (lang, src) = fixture("ci.yml");
    let chunks = chunk::analyze(lang, &src).chunks;
    assert!(chunks.len() > 1);
    assert_covers(&src, &chunks);
    let build = chunk_with(&chunks, "Build every package");
    assert!(
        label_has_item(&build.label, "jobs.build.steps", 2),
        "{}",
        build.label
    );
    let upload = chunk_with(&chunks, "Upload the coverage report");
    assert!(
        label_has_item(&upload.label, "jobs.build.steps", 5),
        "{}",
        upload.label
    );
    let lint = chunk_with(&chunks, "golangci-lint");
    assert!(lint.label.contains("jobs.lint"), "{}", lint.label);
}

#[test]
fn terraform_is_labelled_by_resource_block() {
    let (lang, src) = fixture("main.tf");
    assert_eq!(lang, Lang::Hcl);
    let chunks = chunk::analyze(lang, &src).chunks;
    assert!(chunks.len() > 1);
    assert_covers(&src, &chunks);
    let logs = chunk_with(&chunks, "inventory-logs");
    assert!(
        logs.label.contains(r#"resource "aws_s3_bucket" "logs""#),
        "{}",
        logs.label
    );
    let pab = chunk_with(&chunks, "restrict_public_buckets");
    assert!(
        pab.label
            .contains(r#"resource "aws_s3_bucket_public_access_block" "logs""#),
        "{}",
        pab.label
    );
}

#[test]
fn dockerfile_makefile_and_proto_get_labelled_chunks() {
    let docker = chunks_of("Dockerfile");
    assert_eq!(fixture("Dockerfile").0, Lang::Dockerfile);
    assert_eq!(docker.len(), 2, "one chunk per build stage: {docker:#?}");
    assert_eq!(docker[0].label, "FROM golang:1.22 AS build");
    assert!(docker[0].text.contains("-o /out/server ./cmd/server"));
    assert_eq!(docker[1].label, "FROM gcr.io/distroless/static AS runtime");
    assert!(docker[1].text.starts_with("# Runtime stage"));

    let make = chunks_of("Makefile");
    let make_label = &make[0].label;
    for target in ["all", "test", "clean"] {
        assert!(make_label.contains(target), "{make_label}");
    }

    let proto = chunks_of("api.proto");
    let proto_label = &proto[0].label;
    for item in ["message Item", "service InventoryService", "enum Status"] {
        assert!(proto_label.contains(item), "{proto_label}");
    }
}

#[test]
fn other_config_formats_get_their_own_labels() {
    let cases: &[(&str, Lang, &[&str])] = &[
        ("settings.json", Lang::Json, &["server", "logging"]),
        ("config.toml", Lang::Toml, &["title", "server", "database"]),
        (
            "style.css",
            Lang::Css,
            &["body", ".widget > .title", "@media"],
        ),
        ("guide.md", Lang::Markdown, &["Inventory"]),
        ("index.html", Lang::Html, &["html"]),
        (
            "schema.graphql",
            Lang::GraphQl,
            &["type Item", "type Query"],
        ),
        (
            "CMakeLists.txt",
            Lang::CMake,
            &["project(inventory)", "add_library(geometry)"],
        ),
    ];
    for (file, lang, labels) in cases {
        let (got, src) = fixture(file);
        assert_eq!(got, *lang, "{file}");
        let chunks = chunk::analyze(*lang, &src).chunks;
        assert_covers(&src, &chunks);
        let all: String = chunks
            .iter()
            .map(|c| c.label.as_str())
            .collect::<Vec<_>>()
            .join(" | ");
        for l in *labels {
            assert!(all.contains(l), "{file}: no label {l:?} in {all:?}");
        }
    }
}

#[test]
fn large_json_is_split_by_key_path() {
    let mut src = String::from("{\n  \"routes\": [\n");
    for i in 0..30 {
        src.push_str(&format!(
            "    {{\"path\": \"/r{i}\", \"handler\": \"handle{i}\"}}{}\n",
            if i < 29 { "," } else { "" }
        ));
    }
    src.push_str("  ]\n}\n");
    let chunks = chunk::analyze(Lang::Json, &src).chunks;
    assert!(chunks.len() > 1);
    assert_covers(&src, &chunks);
    let label = &chunk_with(&chunks, "/r25").label;
    assert!(label_has_item(label, "routes", 25), "{label}");
}

// --- Plain text (R11) -------------------------------------------------------

#[test]
fn php_and_shell_fall_back_to_line_chunks() {
    for file in ["index.php", "deploy.sh"] {
        let (lang, src) = fixture(file);
        assert_eq!(lang, Lang::Text, "{file}");
        let chunks = chunk::analyze(lang, &src).chunks;
        assert_eq!(chunks.len(), 1);
        assert_eq!(chunks[0].start_line, 1);
        assert_eq!(chunks[0].end_line, src.lines().count());
        assert_eq!(chunks[0].label, "");
    }
    // A longer file splits into contiguous runs with exact ranges.
    let src: String = (1..=120)
        .map(|i| format!("echo \"step {i} of the deployment\"\n"))
        .collect();
    let chunks = chunk::analyze(Lang::Text, &src).chunks;
    assert!(chunks.len() > 3);
    assert_covers(&src, &chunks);
    assert_eq!(chunks.last().unwrap().end_line, 120);
    for c in &chunks {
        assert!(c.text.len() <= TARGET);
        assert!(
            c.text
                .starts_with(&format!("echo \"step {} ", c.start_line))
        );
    }
}

// --- Filters (R12, R16, KTD19) ----------------------------------------------

fn write(root: &Path, rel: &str, bytes: &[u8]) {
    let p = root.join(rel);
    fs::create_dir_all(p.parent().unwrap()).unwrap();
    fs::write(p, bytes).unwrap();
}

#[test]
fn filtered_files_are_not_indexed() {
    let dir = tempfile::tempdir().unwrap();
    let root = dir.path();
    write(root, "main.go", b"package main\n\nfunc main() {}\n");
    write(root, "package-lock.json", b"{\"lockfileVersion\": 3}\n");
    write(root, "sub/Cargo.lock", b"version = 3\n");
    let long = "var a=1;".repeat(700);
    write(root, "app.min.js", format!("{long}\n{long}\n").as_bytes());
    write(root, "vendor/github.com/x/y/y.go", b"package y\n");
    write(
        root,
        "web/node_modules/left-pad/index.js",
        b"module.exports = 1;\n",
    );
    write(root, "third_party/lib.c", b"int x;\n");
    write(root, "big.txt", "line of text\n".repeat(170_000).as_bytes());
    write(
        root,
        "logo.png",
        b"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x10",
    );
    write(root, "bad.txt", b"caf\xe9 au lait\n\xff\xfe\n");
    write(
        root,
        "gen.pb.go",
        b"// Code generated by protoc-gen-go. DO NOT EDIT.\npackage pb\n",
    );
    write(root, ".env", b"DATABASE_URL=postgres://user:pw@db/app\n");
    write(root, "config/.env.production", b"API=1\n");

    let c = walk::collect(root);
    let indexed: Vec<PathBuf> = c.files.iter().map(|f| f.path.clone()).collect();
    assert_eq!(indexed, vec![PathBuf::from("main.go")]);

    let skipped: Vec<(String, Skip)> = c
        .skipped_files
        .iter()
        .map(|(p, s)| (p.to_string_lossy().replace('\\', "/"), *s))
        .collect();
    let want = vec![
        ("app.min.js".to_string(), Skip::Minified),
        ("bad.txt".to_string(), Skip::InvalidUtf8),
        ("big.txt".to_string(), Skip::TooLarge),
        ("gen.pb.go".to_string(), Skip::Generated),
        ("logo.png".to_string(), Skip::Binary),
        ("package-lock.json".to_string(), Skip::Lockfile),
        ("sub/Cargo.lock".to_string(), Skip::Lockfile),
    ];
    assert_eq!(skipped, want);

    // Vendored directories and secret files are never walked at all.
    let walked = walk::walk(root);
    for p in &walked {
        let s = p.to_string_lossy();
        assert!(
            !s.contains("vendor")
                && !s.contains("node_modules")
                && !s.contains("third_party")
                && !s.contains(".env"),
            "walked {s}"
        );
    }
}

#[test]
fn chunks_that_look_like_secrets_are_skipped_and_counted() {
    let dir = tempfile::tempdir().unwrap();
    let filler: String = (0..12)
        .map(|i| format!("This is ordinary note line number {i} with words.\n"))
        .collect();
    let secrets = [
        "aws_access_key_id = AKIAIOSFODNN7EXAMPLE",
        "-----BEGIN RSA PRIVATE KEY-----",
        "signing_key = 9f86d081884c7d659a2feaa0c55ad015",
        "session_token = q8Zr2Lm9Xc4Vb7Nk1Pw5Ty3H",
    ];
    let mut src = String::new();
    for s in secrets {
        src.push_str(&filler);
        src.push_str(s);
        src.push('\n');
    }
    src.push_str(&filler);
    write(dir.path(), "notes.txt", src.as_bytes());

    let c = walk::collect(dir.path());
    assert_eq!(c.skipped_chunks, secrets.len());
    let file = &c.files[0];
    assert!(!file.chunks.is_empty());
    for chunk in &file.chunks {
        for s in secrets {
            assert!(!chunk.text.contains(s), "kept a secret chunk: {s}");
        }
        assert!(!filter::looks_secret(&chunk.text));
    }
}

#[test]
fn invalid_utf8_is_skipped_without_crashing() {
    assert_eq!(
        filter::check("x.go", b"package x\n\xc3\x28\n".to_vec()),
        Err(Skip::InvalidUtf8)
    );
}
