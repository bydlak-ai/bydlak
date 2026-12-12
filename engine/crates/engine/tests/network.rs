//! R2: indexing and search make no network syscall.
//!
//! On Linux the engine runs in a network-less namespace (`unshare -rn`)
//! under `strace -e trace=%network`, indexes the parity corpus, answers a
//! search and a symbol lookup, and shuts down; the trace must hold no
//! network syscall at all. CI's engine job sets `BYDLAK_NETCHECK=1`, which
//! makes missing tools a failure instead of a skip. Elsewhere (macOS) the
//! test only reports that it was skipped.

#[cfg(target_os = "linux")]
mod linux {
    use std::io::{BufRead, BufReader, Write};
    use std::process::{Command, Stdio};
    use std::time::{Duration, Instant};

    use serde_json::{Value, json};

    fn have(tool: &str, arg: &str) -> bool {
        Command::new(tool)
            .arg(arg)
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .status()
            .is_ok_and(|s| s.success())
    }

    pub fn run() {
        let required = std::env::var("BYDLAK_NETCHECK").is_ok_and(|v| v == "1");
        // `unshare -rn true` also proves user namespaces are allowed here.
        let ok = have("strace", "-V")
            && Command::new("unshare")
                .args(["-rn", "true"])
                .stdin(Stdio::null())
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .status()
                .is_ok_and(|s| s.success());
        if !ok {
            assert!(
                !required,
                "BYDLAK_NETCHECK=1 but strace or unshare -rn is unavailable"
            );
            eprintln!("skipped: needs strace and unprivileged unshare -rn");
            return;
        }
        let corpus = concat!(env!("CARGO_MANIFEST_DIR"), "/tests/parity/corpus");
        let cache = tempfile::tempdir().unwrap();
        let trace = cache.path().join("trace.txt");
        let mut child = Command::new("unshare")
            .args(["-rn", "strace", "-f", "-qq", "-e", "trace=%network", "-o"])
            .arg(&trace)
            .arg(env!("CARGO_BIN_EXE_bydlak-engine"))
            .args(["--root", corpus, "--cache"])
            .arg(cache.path().join("ws"))
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn()
            .expect("spawn engine under strace");
        let mut stdin = child.stdin.take().unwrap();
        let mut out = BufReader::new(child.stdout.take().unwrap());
        let mut call = |id: i64, method: &str, params: Value| -> Value {
            let frame = json!({"jsonrpc": "2.0", "id": id, "method": method, "params": params});
            writeln!(stdin, "{frame}").unwrap();
            stdin.flush().unwrap();
            let mut line = String::new();
            out.read_line(&mut line).unwrap();
            serde_json::from_str(&line).unwrap()
        };
        call(
            1,
            "initialize",
            json!({"protocolVersion": "2024-11-05", "capabilities": {}}),
        );
        let start = Instant::now();
        let mut id = 2;
        while call(id, "bydlak/status", json!({}))["result"]["state"] != "ready" {
            assert!(start.elapsed() < Duration::from_secs(120), "never ready");
            std::thread::sleep(Duration::from_millis(50));
            id += 1;
        }
        let r = call(
            1000,
            "tools/call",
            json!({"name": "search_code", "arguments": {"query": "where are retries configured"}}),
        );
        assert!(
            r["result"]["content"][0]["text"]
                .as_str()
                .unwrap()
                .contains("repository-data")
        );
        call(
            1001,
            "tools/call",
            json!({"name": "find_symbol", "arguments": {"name": "Retry"}}),
        );
        call(1002, "bydlak/shutdown", json!({}));
        assert!(child.wait().unwrap().success());

        let log = std::fs::read_to_string(&trace).unwrap();
        let calls: Vec<&str> = log
            .lines()
            .filter(|l| !l.contains("+++") && !l.contains("---") && l.contains('('))
            .collect();
        assert!(calls.is_empty(), "network syscalls:\n{}", calls.join("\n"));
    }
}

#[test]
fn search_makes_no_network_syscall() {
    #[cfg(target_os = "linux")]
    linux::run();
    #[cfg(not(target_os = "linux"))]
    eprintln!("skipped: enforced on Linux CI (unshare -rn + strace)");
}
