//! `bydlak-engine`: Bydlak's code intelligence engine, run as a child process.
//!
//! It speaks MCP (newline-delimited JSON-RPC 2.0) on stdin and stdout and logs
//! to stderr only. One thread reads stdin; requests run on a small worker
//! pool; responses are written one JSON object per line under a lock. The
//! engine exits when stdin closes, so it cannot outlive Bydlak (ADR-0042).

mod protocol;

use std::io::{self, BufRead, Write};
use std::process;
use std::sync::mpsc::{self, Receiver, Sender};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

use serde_json::Value;

use protocol::{After, Frame};

/// How long stdin EOF or `bydlak/shutdown` waits for in-flight requests.
const DRAIN_TIMEOUT: Duration = Duration::from_millis(500);

const MAX_WORKERS: usize = 4;

struct Job {
    id: Value,
    method: String,
    params: Value,
}

type Output = Arc<Mutex<io::Stdout>>;

fn main() {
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
        thread::spawn(move || {
            worker(&rx, &out);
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
                let (reply, after) = protocol::handle(id, &method, &params);
                debug_assert_eq!(after, After::Exit);
                write_frame(&out, &reply);
                process::exit(0);
            }
            Frame::Request { id, method, params } => {
                if job_tx.send(Job { id, method, params }).is_err() {
                    break;
                }
            }
        }
    }
    drain(job_tx, &done_rx, workers);
    process::exit(0);
}

fn worker(rx: &Mutex<Receiver<Job>>, out: &Output) {
    loop {
        // Hold the receiver lock only while taking a job.
        let job = match rx.lock() {
            Ok(rx) => rx.recv(),
            Err(_) => return,
        };
        let Ok(job) = job else { return };
        let (reply, _) = protocol::handle(job.id, &job.method, &job.params);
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
