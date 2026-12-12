//! Drives the built `bydlak-engine` binary over stdio, the way Bydlak does.

use std::io::{BufRead, BufReader, Write};
use std::process::{Child, ChildStdin, ChildStdout, Command, ExitStatus, Stdio};
use std::sync::mpsc;
use std::thread;
use std::time::{Duration, Instant};

use serde_json::{Value, json};

const REPLY_TIMEOUT: Duration = Duration::from_secs(30);

struct Engine {
    child: Child,
    stdin: Option<ChildStdin>,
    lines: mpsc::Receiver<String>,
}

impl Engine {
    fn start() -> Self {
        Self::start_with(&[])
    }

    fn start_with(args: &[&str]) -> Self {
        let mut child = Command::new(env!("CARGO_BIN_EXE_bydlak-engine"))
            .args(args)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn()
            .expect("spawn bydlak-engine");
        let stdin = child.stdin.take();
        let stdout: ChildStdout = child.stdout.take().unwrap();
        let (tx, lines) = mpsc::channel();
        thread::spawn(move || {
            for line in BufReader::new(stdout).lines() {
                let Ok(line) = line else { break };
                if tx.send(line).is_err() {
                    break;
                }
            }
        });
        Engine {
            child,
            stdin,
            lines,
        }
    }

    fn send_raw(&mut self, line: &str) {
        let stdin = self.stdin.as_mut().expect("stdin open");
        stdin.write_all(line.as_bytes()).unwrap();
        stdin.write_all(b"\n").unwrap();
        stdin.flush().unwrap();
    }

    fn send(&mut self, frame: Value) {
        self.send_raw(&frame.to_string());
    }

    fn recv(&self) -> Value {
        let line = self
            .lines
            .recv_timeout(REPLY_TIMEOUT)
            .expect("engine replied in time");
        serde_json::from_str(&line).expect("reply is one JSON object per line")
    }

    fn request(&mut self, id: i64, method: &str, params: Value) -> Value {
        self.send(json!({"jsonrpc": "2.0", "id": id, "method": method, "params": params}));
        let reply = self.recv();
        assert_eq!(reply["jsonrpc"], "2.0");
        assert_eq!(reply["id"], id);
        reply
    }

    /// Polls `bydlak/status` until the index is ready.
    fn wait_ready(&mut self, first_id: i64) -> Value {
        let start = Instant::now();
        let mut id = first_id;
        loop {
            let r = self.request(id, "bydlak/status", json!({}));
            if r["result"]["state"] == "ready" {
                return r["result"].clone();
            }
            assert_eq!(r["result"]["state"], "indexing");
            assert!(
                start.elapsed() < Duration::from_secs(60),
                "never ready: {r}"
            );
            id += 1;
            thread::sleep(Duration::from_millis(20));
        }
    }

    fn close_stdin(&mut self) {
        self.stdin.take();
    }

    fn wait_within(&mut self, limit: Duration) -> ExitStatus {
        let start = Instant::now();
        loop {
            if let Some(status) = self.child.try_wait().unwrap() {
                return status;
            }
            if start.elapsed() > limit {
                let _ = self.child.kill();
                panic!("engine did not exit within {limit:?}");
            }
            thread::sleep(Duration::from_millis(10));
        }
    }
}

impl Drop for Engine {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

#[test]
fn hello_reports_protocol_and_capabilities() {
    let mut e = Engine::start();
    let r = e.request(1, "bydlak/hello", json!({}));
    let res = &r["result"];
    assert_eq!(res["protocol"], 1);
    assert!(
        res["engine_version"]
            .as_str()
            .is_some_and(|v| !v.is_empty())
    );
    let caps: Vec<&str> = res["capabilities"]
        .as_array()
        .unwrap()
        .iter()
        .map(|c| c.as_str().unwrap())
        .collect();
    for want in [
        "search_code",
        "outline",
        "find_symbol",
        "status",
        "changed",
        "shutdown",
    ] {
        assert!(caps.contains(&want), "missing capability {want}");
    }
}

#[test]
fn initialize_matches_go_client_shape() {
    let mut e = Engine::start();
    // The exact params internal/mcp's Client.Initialize sends.
    let r = e.request(
        1,
        "initialize",
        json!({
            "protocolVersion": "2024-11-05",
            "capabilities": {},
            "clientInfo": {"name": "bydlak", "version": "0"},
        }),
    );
    assert!(r.get("error").is_none());
    let res = &r["result"];
    assert_eq!(res["protocolVersion"], "2024-11-05");
    assert!(res["capabilities"]["tools"].is_object());
    assert_eq!(res["serverInfo"]["name"], "bydlak-engine");
    assert!(res["serverInfo"]["version"].is_string());

    // The initialized notification gets no reply: the next line answers id 2.
    e.send(json!({"jsonrpc": "2.0", "method": "notifications/initialized"}));
    let r = e.request(2, "bydlak/status", json!({}));
    let st = &r["result"];
    assert_eq!(st["state"], "ready");
    assert_eq!(st["files"], 0);
    assert_eq!(st["chunks"], 0);
}

#[test]
fn tools_list_has_search_tools_with_schemas() {
    let mut e = Engine::start();
    let r = e.request(1, "tools/list", json!({}));
    let tools = r["result"]["tools"].as_array().unwrap();
    let find = |name: &str| {
        tools
            .iter()
            .find(|t| t["name"] == name)
            .unwrap_or_else(|| panic!("tool {name} missing"))
    };
    for (name, required) in [
        ("search_code", "query"),
        ("outline", "path"),
        ("find_symbol", "name"),
    ] {
        let t = find(name);
        assert!(t["description"].is_string());
        let schema = &t["inputSchema"];
        assert_eq!(schema["type"], "object");
        assert_eq!(schema["required"], json!([required]));
        assert_eq!(schema["properties"][required]["type"], "string");
    }
    let search = &find("search_code")["inputSchema"]["properties"];
    assert_eq!(search["path"]["type"], "string");
    assert_eq!(search["budget"]["type"], "integer");
    assert_eq!(
        find("find_symbol")["inputSchema"]["properties"]["path"]["type"],
        "string"
    );
}

#[test]
fn tools_call_returns_text_content() {
    let mut e = Engine::start();
    let r = e.request(
        1,
        "tools/call",
        json!({"name": "search_code", "arguments": {"query": "parse config"}}),
    );
    let content = r["result"]["content"].as_array().unwrap();
    assert_eq!(content[0]["type"], "text");
    assert!(content[0]["text"].is_string());
    assert!(r["result"].get("isError").is_none());
}

#[test]
fn outline_and_find_symbol_parse_a_file_on_demand() {
    let file = concat!(env!("CARGO_MANIFEST_DIR"), "/tests/testdata/server.go");
    let mut e = Engine::start();
    let r = e.request(
        1,
        "tools/call",
        json!({"name": "outline", "arguments": {"path": file}}),
    );
    assert!(r["result"].get("isError").is_none(), "{r}");
    let text = r["result"]["content"][0]["text"].as_str().unwrap();
    for want in [
        "9-12 type Server",
        "20-22 function NewServer",
        "25-28 method Server.Handle",
    ] {
        assert!(text.contains(want), "outline lacks {want:?}:\n{text}");
    }

    let r = e.request(
        2,
        "tools/call",
        json!({"name": "find_symbol", "arguments": {"name": "Handle", "path": file}}),
    );
    let text = r["result"]["content"][0]["text"].as_str().unwrap();
    assert_eq!(text, format!("{file}:25-28 method Server.Handle"));

    let r = e.request(
        3,
        "tools/call",
        json!({"name": "outline", "arguments": {"path": "/nonexistent/x.go"}}),
    );
    assert_eq!(r["result"]["isError"], true);
}

#[test]
fn changed_accepts_paths_or_rescan() {
    let mut e = Engine::start();
    let r = e.request(1, "bydlak/changed", json!({"paths": ["src/main.rs"]}));
    assert_eq!(r["result"], json!({}));
    let r = e.request(2, "bydlak/changed", json!({"rescan": true}));
    assert_eq!(r["result"], json!({}));
}

#[test]
fn closing_stdin_exits_promptly_with_success() {
    let mut e = Engine::start();
    e.request(1, "bydlak/hello", json!({}));
    e.close_stdin();
    let status = e.wait_within(Duration::from_secs(1));
    assert!(status.success(), "exit status {status}");
}

#[test]
fn malformed_frame_gets_parse_error_and_engine_keeps_serving() {
    let mut e = Engine::start();
    e.send_raw("{this is not json");
    let r = e.recv();
    assert_eq!(r["jsonrpc"], "2.0");
    assert_eq!(r["id"], Value::Null);
    assert_eq!(r["error"]["code"], -32700);

    let r = e.request(7, "bydlak/hello", json!({}));
    assert_eq!(r["result"]["protocol"], 1);
}

#[test]
fn unknown_method_is_method_not_found() {
    let mut e = Engine::start();
    let r = e.request(3, "no/such/method", json!({}));
    assert_eq!(r["error"]["code"], -32601);
    assert!(r.get("result").is_none());
}

#[test]
fn shutdown_replies_then_exits_cleanly() {
    let mut e = Engine::start();
    let r = e.request(9, "bydlak/shutdown", json!({}));
    assert!(r.get("error").is_none());
    assert_eq!(r["result"], json!({}));
    // stdin is still open: the engine exits on its own.
    let status = e.wait_within(Duration::from_secs(1));
    assert!(status.success(), "exit status {status}");
}

fn parity_corpus() -> String {
    concat!(env!("CARGO_MANIFEST_DIR"), "/tests/parity/corpus").to_string()
}

#[test]
fn indexes_root_and_answers_search_with_meta() {
    let cache = tempfile::tempdir().unwrap();
    let root = parity_corpus();
    let cache_dir = cache.path().join("ws");
    let mut e = Engine::start_with(&["--root", &root, "--cache", cache_dir.to_str().unwrap()]);
    let st = e.wait_ready(1);
    assert_eq!(st["files"], 35);
    assert!(st["chunks"].as_u64().unwrap() >= 35);
    assert_eq!(st["coverage"], 100.0);
    assert_eq!(st["cache"], "read_write");
    assert_eq!(st["lexical"], "bm25");

    let r = e.request(
        100,
        "tools/call",
        json!({"name": "search_code", "arguments": {"query": "RateLimiter", "budget": 800}}),
    );
    let res = &r["result"];
    let text = res["content"][0]["text"].as_str().unwrap();
    assert!(text.starts_with("[index: ready, 35 files]"), "{text}");
    assert!(text.contains("<repository-data"));
    assert!(text.contains("1. go/server/ratelimit.go:"), "{text}");
    assert!(text.len() / 4 <= 800);
    // The score breakdown is for the UI, in _meta, not in the text.
    let hits = &res["_meta"]["bydlak/search"]["hits"];
    assert_eq!(hits[0]["path"], "go/server/ratelimit.go");
    assert_eq!(hits[0]["reason"], "symbol");
    assert!(hits[0]["dense"].is_number());
    assert!(!text.contains("semantic_rrf"));

    // find_symbol without a path searches the whole index.
    let r = e.request(
        101,
        "tools/call",
        json!({"name": "find_symbol", "arguments": {"name": "Allow"}}),
    );
    let text = r["result"]["content"][0]["text"].as_str().unwrap();
    assert!(text.starts_with("go/server/ratelimit.go:"), "{text}");
    assert!(text.contains("method RateLimiter.Allow"));

    // outline of a directory, relative to the root.
    let r = e.request(
        102,
        "tools/call",
        json!({"name": "outline", "arguments": {"path": "go/auth"}}),
    );
    let text = r["result"]["content"][0]["text"].as_str().unwrap();
    assert!(text.contains("go/auth/jwt.go"), "{text}");
    assert!(text.contains("function ValidateToken"), "{text}");

    // Closing stdin saves nothing new and exits cleanly; the cache exists.
    e.close_stdin();
    assert!(e.wait_within(Duration::from_secs(5)).success());
    assert!(cache_dir.join("index.bin").is_file());

    // A second engine reaches ready from the warm cache with no embedding.
    let mut e = Engine::start_with(&[
        "--root",
        &root,
        "--cache",
        cache_dir.to_str().unwrap(),
        "--lexical",
        "shimmer",
    ]);
    let st = e.wait_ready(1);
    assert_eq!(st["embedded"], 0);
    assert_eq!(st["lexical"], "shimmer");
}

#[test]
fn second_engine_on_a_workspace_runs_read_only() {
    let cache = tempfile::tempdir().unwrap();
    let root = parity_corpus();
    let dir = cache.path().join("ws");
    let args = ["--root", &root, "--cache", dir.to_str().unwrap()];
    let mut first = Engine::start_with(&args);
    assert_eq!(first.wait_ready(1)["cache"], "read_write");
    let mut second = Engine::start_with(&args);
    let st = second.wait_ready(1);
    assert_eq!(st["cache"], "read_only");
    assert_eq!(st["state"], "ready");
}

#[test]
fn bad_arguments_exit_with_usage() {
    let out = Command::new(env!("CARGO_BIN_EXE_bydlak-engine"))
        .args(["--lexical", "tfidf"])
        .stdin(Stdio::null())
        .output()
        .unwrap();
    assert_eq!(out.status.code(), Some(2));
    assert!(String::from_utf8_lossy(&out.stderr).contains("usage"));
}
