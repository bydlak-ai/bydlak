//! The engine's walk against the shared ignore fixture (KTD8). The Go policy
//! (`internal/codeintel/policy_test.go`) runs against the same fixture, so
//! the two implementations cannot drift apart silently.

use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};

use bydlak_engine::walk::{self, Class, Policy};

fn fixture() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("../../../testdata/ignore-conformance")
}

/// Copies the fixture tree into `dst`, renaming each leading `dot_` to `.`.
fn materialize(src: &Path, dst: &Path) {
    fs::create_dir_all(dst).unwrap();
    for entry in fs::read_dir(src).unwrap() {
        let entry = entry.unwrap();
        let name = entry.file_name().into_string().unwrap();
        let name = match name.strip_prefix("dot_") {
            Some(rest) => format!(".{rest}"),
            None => name,
        };
        let to = dst.join(name);
        if entry.file_type().unwrap().is_dir() {
            materialize(&entry.path(), &to);
        } else {
            fs::copy(entry.path(), &to).unwrap();
        }
    }
}

fn expected() -> BTreeMap<String, String> {
    let raw = fs::read_to_string(fixture().join("expected.json")).unwrap();
    let v: serde_json::Value = serde_json::from_str(&raw).unwrap();
    v["paths"]
        .as_object()
        .unwrap()
        .iter()
        .map(|(k, v)| (k.clone(), v.as_str().unwrap().to_string()))
        .collect()
}

fn tree() -> tempfile::TempDir {
    let dir = tempfile::tempdir().unwrap();
    materialize(&fixture().join("tree"), dir.path());
    dir
}

#[test]
fn policy_classifies_every_fixture_path_like_go() {
    let dir = tree();
    let policy = Policy::new(dir.path());
    let mut wrong = Vec::new();
    for (path, want) in expected() {
        let is_dir = path.ends_with('/');
        let got = policy.classify(Path::new(path.trim_end_matches('/')), is_dir);
        if got.as_str() != want {
            wrong.push(format!("{path}: got {}, want {want}", got.as_str()));
        }
    }
    assert!(wrong.is_empty(), "misclassified:\n{}", wrong.join("\n"));
}

#[test]
fn walk_includes_exactly_the_allowed_files() {
    let dir = tree();
    let walked: Vec<String> = walk::walk(dir.path())
        .iter()
        .map(|p| p.to_string_lossy().replace('\\', "/"))
        .collect();
    let allowed: Vec<String> = expected()
        .into_iter()
        .filter(|(p, c)| !p.ends_with('/') && c == Class::Allowed.as_str())
        .map(|(p, _)| p)
        .collect();
    assert_eq!(walked, allowed);
}

#[test]
fn collect_indexes_every_allowed_file() {
    // No allowed fixture file is a lockfile, vendored, minified, generated,
    // binary or oversized, so the content filters drop nothing here.
    let dir = tree();
    let c = walk::collect(dir.path());
    assert!(c.skipped_files.is_empty(), "{:?}", c.skipped_files);
    let indexed: Vec<String> = c
        .files
        .iter()
        .map(|f| f.path.to_string_lossy().replace('\\', "/"))
        .collect();
    let allowed: Vec<String> = expected()
        .into_iter()
        .filter(|(p, c)| !p.ends_with('/') && c == "allowed")
        .map(|(p, _)| p)
        .collect();
    assert_eq!(indexed, allowed);
}

#[test]
fn git_info_exclude_is_not_consulted() {
    let dir = tree();
    fs::create_dir_all(dir.path().join(".git/info")).unwrap();
    fs::write(dir.path().join(".git/info/exclude"), "README.md\n").unwrap();
    fs::write(dir.path().join(".git/HEAD"), "ref: refs/heads/main\n").unwrap();
    let walked = walk::walk(dir.path());
    assert!(walked.contains(&PathBuf::from("README.md")));
    assert!(!walked.iter().any(|p| p.starts_with(".git")));
}
