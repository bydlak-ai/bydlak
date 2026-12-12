//! `bydlak-engine`: Bydlak's code intelligence engine, run as a child process.
//!
//! It speaks MCP (newline-delimited JSON-RPC 2.0) on stdin and stdout and logs
//! to stderr only. One thread reads stdin; requests run on a small worker
//! pool; responses are written one JSON object per line under a lock. The
//! engine exits when stdin closes, so it cannot outlive Bydlak (ADR-0042).
//!
//!     bydlak-engine [--root DIR] [--cache DIR] [--lexical bm25|shimmer]
//!
//! With `--root` it indexes that workspace in the background; `--cache` is
//! its index cache directory. Without `--root` it serves file-level outline
//! and symbol lookups only.

mod protocol;

use std::io::{self, BufRead, Write};
use std::path::PathBuf;
use std::process;
use std::sync::mpsc::{self, Receiver, Sender};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

use bydlak_engine::engine::{Engine, Options};
use bydlak_engine::lexical::Mode;
use serde_json::Value;

use protocol::{After, Frame, Server};

/// How long stdin EOF or `bydlak/shutdown` waits for in-flight requests.
const DRAIN_TIMEOUT: Duration = Duration::from_millis(500);

const MAX_WORKERS: usize = 4;

/// How often the freshness and cache-save timers are checked.
const TICK: Duration = Duration::from_secs(1);

fn usage(msg: &str) -> ! {
    eprintln!("bydlak-engine: {msg}");
    eprintln!("usage: bydlak-engine [--root DIR] [--cache DIR] [--lexical bm25|shimmer]");
    process::exit(2);
}

fn parse_args() -> (Option<PathBuf>, Option<PathBuf>, Mode) {
    let mut root = None;
    let mut cache = None;
    let mut mode = Mode::Bm25;
    let mut args = std::env::args().skip(1);
    while let Some(a) = args.next() {
        let (flag, inline) = match a.split_once('=') {
            Some((f, v)) => (f.to_string(), Some(v.to_string())),
            None => (a.clone(), None),
        };
        let mut value = || {
            inline
                .clone()
                .or_else(|| args.next())
                .unwrap_or_else(|| usage(&format!("{flag} needs a value")))
        };
        match flag.as_str() {
            "--root" => root = Some(PathBuf::from(value())),
            "--cache" => cache = Some(PathBuf::from(value())),
            "--lexical" => {
                let v = value();
                mode = Mode::parse(&v).unwrap_or_else(|| usage(&format!("unknown --lexical {v}")));
            }
            other => usage(&format!("unknown argument {other}")),
        }
    }
    (root, cache, mode)
}

struct Job {
    id: Value,
    method: String,
    params: Value,
}

type Output = Arc<Mutex<io::Stdout>>;

fn main() {
    let (root, cache, lexical) = parse_args();
    let engine = root.map(|root| {
        let mut opts = Options::new(root);
        opts.cache = cache;
        opts.lexical = lexical;
        opts.evict = true;
        let e = Engine::open(opts);
        e.start();
        let ticker = Arc::clone(&e);
        thread::spawn(move || {
            loop {
                thread::sleep(TICK);
                ticker.tick();
            }
        });
        e
    });
    let srv = Arc::new(Server {
        engine: engine.clone(),
    });
    let out: Output = Arc::new(Mutex::new(io::stdout()));
    let workers = thread::available_parallelism()
        .map_or(1, |n| n.get())
        .min(MAX_WORKERS);
    let (job_tx, job_rx) = mpsc::channel::<Job>();
    let job_rx = Arc::new(Mutex::new(job_rx));
    let (done_tx, done_rx) = mpsc::channel::<()>();
    for _ in 0..workers {
        let rx = Arc::clone(&job_rx);
        let out = Arc::clone(&out);
        let done = done_tx.clone();
        let srv = Arc::clone(&srv);
        thread::spawn(move || {
            worker(&srv, &rx, &out);
            let _ = done.send(());
        });
    }
    drop(done_tx);

    eprintln!(
        "bydlak-engine {} ready ({workers} workers)",
        protocol::ENGINE_VERSION
    );

    let stdin = io::stdin();
    let mut input = stdin.lock();
    let mut buf = Vec::new();
    loop {
        buf.clear();
        match input.read_until(b'\n', &mut buf) {
            Ok(0) => break,
            Ok(_) => {}
            Err(e) => {
                eprintln!("bydlak-engine: reading stdin: {e}");
                break;
            }
        }
        let line = String::from_utf8_lossy(&buf);
        let line = line.trim();
        if line.is_empty() {
            continue;
        }
        match protocol::decode(line) {
            Frame::Invalid(reply) => {
                if let Some(reply) = reply {
                    write_frame(&out, &reply);
                }
            }
            Frame::Notification { method } => {
                if method != "notifications/initialized" {
                    eprintln!("bydlak-engine: ignoring notification {method}");
                }
            }
            Frame::Request { id, method, params } if method == "bydlak/shutdown" => {
                // Let earlier requests finish so their replies precede this one.
                drain(job_tx, &done_rx, workers);
                let (reply, after) = protocol::handle(&srv, id, &method, &params);
                debug_assert_eq!(after, After::Exit);
                if let Some(e) = &engine {
                    e.save_if_dirty();
                }
                write_frame(&out, &reply);
                process::exit(0);
            }
            Frame::Request { id, method, params } if method == "bydlak/status" => {
                // Answered here, not queued: it only reads counters, and
                // Bydlak takes three unanswered status requests for a hung
                // engine. Queued behind a long rescan on a machine with one
                // or two workers, it would get a busy engine killed.
                let (reply, _) = protocol::handle(&srv, id, &method, &params);
                write_frame(&out, &reply);
            }
            Frame::Request { id, method, params } => {
                if job_tx.send(Job { id, method, params }).is_err() {
                    break;
                }
            }
        }
    }
    drain(job_tx, &done_rx, workers);
    if let Some(e) = &engine {
        e.save_if_dirty();
    }
    process::exit(0);
}

fn worker(srv: &Server, rx: &Mutex<Receiver<Job>>, out: &Output) {
    loop {
        // Hold the receiver lock only while taking a job.
        let job = match rx.lock() {
            Ok(rx) => rx.recv(),
            Err(_) => return,
        };
        let Ok(job) = job else { return };
        let (reply, _) = protocol::handle(srv, job.id, &job.method, &job.params);
        write_frame(out, &reply);
    }
}

/// Closes the job queue and waits, up to `DRAIN_TIMEOUT`, for workers to finish.
fn drain(job_tx: Sender<Job>, done_rx: &Receiver<()>, workers: usize) {
    drop(job_tx);
    let deadline = Instant::now() + DRAIN_TIMEOUT;
    for _ in 0..workers {
        let left = deadline.saturating_duration_since(Instant::now());
        if done_rx.recv_timeout(left).is_err() {
            eprintln!("bydlak-engine: exiting with requests still running");
            return;
        }
    }
}

fn write_frame(out: &Output, frame: &Value) {
    let mut line = match serde_json::to_vec(frame) {
        Ok(b) => b,
        Err(e) => {
            eprintln!("bydlak-engine: encoding response: {e}");
            return;
        }
    };
    line.push(b'\n');
    let mut out = out.lock().unwrap_or_else(|p| p.into_inner());
    if let Err(e) = out.write_all(&line).and_then(|()| out.flush()) {
        // The reader of our stdout is gone; nobody is left to serve.
        eprintln!("bydlak-engine: writing stdout: {e}");
        process::exit(0);
    }
}
