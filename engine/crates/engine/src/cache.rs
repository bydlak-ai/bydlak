//! The disk cache (R8, KTD6, KTD16).
//!
//! One directory per workspace, `<user cache>/bydlak/index/<root-sha16>/`,
//! chosen by Bydlak and passed as `--cache`. It holds:
//!
//! - `index.bin`: a magic number, the format version, a manifest (JSON:
//!   model, root, sizes and an xxh3 checksum of the payload), then the
//!   payload: file records with their chunks and symbols, and embeddings
//!   keyed by chunk content hash. It is written to a temp file and renamed
//!   into place, so a crash mid-write leaves the previous file whole. A file
//!   that fails any check is discarded and the index rebuilt; it never
//!   crashes the engine.
//! - `writer.lock`: the first engine to take an exclusive lock on it writes
//!   the cache; every other engine for the workspace runs read-only and
//!   never writes (KTD6). The lock is held for the engine's lifetime.
//! - `opened`: when the workspace was last opened, for eviction.
//!
//! Eviction runs across the parent directory when an engine opens its cache
//! for writing: workspaces unopened for 30 days go, then the least recently
//! opened until the total is under 2 GB, skipping any whose lock is held.

use std::fs::{self, File, OpenOptions, TryLockError};
use std::io::{self, Write};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use serde::{Deserialize, Serialize};
use twox_hash::XxHash3_64;

use crate::outline::Symbol;

/// Bumped whenever the layout of `index.bin` changes; an older file is
/// discarded and rebuilt.
pub const FORMAT_VERSION: u32 = 1;
pub const MAGIC: &[u8; 8] = b"BYDLKIDX";
pub const DATA_FILE: &str = "index.bin";
pub const LOCK_FILE: &str = "writer.lock";
pub const OPENED_FILE: &str = "opened";

pub const MAX_TOTAL: u64 = 2 * 1024 * 1024 * 1024;
pub const MAX_AGE: Duration = Duration::from_secs(30 * 24 * 60 * 60);

/// A chunk as cached.
#[derive(Debug, Clone, PartialEq)]
pub struct CachedChunk {
    pub start_line: usize,
    pub end_line: usize,
    pub label: String,
    pub text: String,
    pub hash: u128,
}

/// A file as cached, with what was true of it when it was indexed.
#[derive(Debug, Clone, PartialEq)]
pub struct CachedFile {
    pub path: String,
    pub lang: String,
    pub mtime_ns: u64,
    pub size: u64,
    pub skipped_secrets: u32,
    pub chunks: Vec<CachedChunk>,
    pub symbols: Vec<Symbol>,
}

/// Everything the cache holds.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Snapshot {
    pub files: Vec<CachedFile>,
    pub dim: usize,
    pub vectors: Vec<(u128, Vec<f32>)>,
}

#[derive(Serialize, Deserialize)]
struct Manifest {
    format: u32,
    model: String,
    root: String,
    saved_at: u64,
    payload_len: u64,
    checksum: String,
    files: usize,
    vectors: usize,
}

/// How this engine uses the cache directory.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Access {
    ReadWrite,
    /// Another engine holds the writer lock: load, never write.
    ReadOnly,
}

impl Access {
    pub fn name(self) -> &'static str {
        match self {
            Access::ReadWrite => "read_write",
            Access::ReadOnly => "read_only",
        }
    }
}

/// One workspace's cache directory.
pub struct Store {
    dir: PathBuf,
    access: Access,
    model: String,
    root: String,
    /// Held for the engine's lifetime in read-write mode.
    _lock: Option<File>,
}

impl Store {
    /// Opens the cache directory, taking the writer lock if it is free.
    /// In read-write mode it records the open time and clears temp files a
    /// crashed writer left behind.
    pub fn open(dir: &Path, model: &str, root: &str) -> Store {
        let mut lock = None;
        let mut access = Access::ReadOnly;
        if fs::create_dir_all(dir).is_ok()
            && let Ok(f) = OpenOptions::new()
                .create(true)
                .truncate(false)
                .write(true)
                .open(dir.join(LOCK_FILE))
        {
            match f.try_lock() {
                Ok(()) => {
                    access = Access::ReadWrite;
                    lock = Some(f);
                }
                Err(TryLockError::WouldBlock) => {}
                Err(TryLockError::Error(e)) => {
                    eprintln!("bydlak-engine: cache lock {}: {e}", dir.display());
                }
            }
        }
        let s = Store {
            dir: dir.to_path_buf(),
            access,
            model: model.to_string(),
            root: root.to_string(),
            _lock: lock,
        };
        if access == Access::ReadWrite {
            let _ = fs::write(dir.join(OPENED_FILE), unix_now().to_string());
            if let Ok(rd) = fs::read_dir(dir) {
                for e in rd.flatten() {
                    if e.file_name().to_string_lossy().starts_with("index.bin.tmp") {
                        let _ = fs::remove_file(e.path());
                    }
                }
            }
        }
        s
    }

    pub fn access(&self) -> Access {
        self.access
    }

    pub fn dir(&self) -> &Path {
        &self.dir
    }

    /// Loads the cache. Any failure discards it (deleting the file in
    /// read-write mode) and returns `None`.
    pub fn load(&self) -> Option<Snapshot> {
        let path = self.dir.join(DATA_FILE);
        let bytes = fs::read(&path).ok()?;
        match decode(&bytes, &self.model) {
            Ok(s) => Some(s),
            Err(why) => {
                eprintln!("bydlak-engine: discarding index cache ({why}); rebuilding");
                if self.access == Access::ReadWrite {
                    let _ = fs::remove_file(&path);
                }
                None
            }
        }
    }

    /// Writes the snapshot through a temp file and a rename. A no-op in
    /// read-only mode.
    pub fn save(&self, snap: &Snapshot) -> io::Result<()> {
        if self.access != Access::ReadWrite {
            return Ok(());
        }
        self.write(&encode(snap, &self.model, &self.root))
    }

    /// Finishes an encoded payload and writes it, as [`Store::save`] does a
    /// snapshot. A no-op in read-only mode.
    pub fn save_encoded(&self, e: Encoder) -> io::Result<()> {
        if self.access != Access::ReadWrite {
            return Ok(());
        }
        self.write(&e.finish(&self.model, &self.root, unix_now()))
    }

    fn write(&self, bytes: &[u8]) -> io::Result<()> {
        static SEQ: AtomicU64 = AtomicU64::new(0);
        let seq = SEQ.fetch_add(1, Ordering::Relaxed);
        let tmp = self
            .dir
            .join(format!("{DATA_FILE}.tmp.{}.{seq}", std::process::id()));
        let mut f = File::create(&tmp)?;
        f.write_all(bytes)?;
        f.sync_all()?;
        drop(f);
        fs::rename(&tmp, self.dir.join(DATA_FILE))
    }
}

pub fn unix_now() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_or(0, |d| d.as_secs())
}

/// Hashes chunk text for the embedding table.
pub fn content_hash(text: &str) -> u128 {
    twox_hash::XxHash3_128::oneshot(text.as_bytes())
}

fn checksum(b: &[u8]) -> String {
    format!("{:016x}", XxHash3_64::oneshot(b))
}

/// Serializes a snapshot into the `index.bin` layout.
pub fn encode(snap: &Snapshot, model: &str, root: &str) -> Vec<u8> {
    encode_at(snap, model, root, unix_now())
}

/// [`encode`] with a given save time, the only input besides the snapshot
/// that the bytes depend on.
pub fn encode_at(snap: &Snapshot, model: &str, root: &str, saved_at: u64) -> Vec<u8> {
    let mut e = Encoder::new(snap.files.len());
    for f in &snap.files {
        e.file(
            &f.path,
            &f.lang,
            f.mtime_ns,
            f.size,
            f.skipped_secrets,
            f.chunks.len(),
        );
        for c in &f.chunks {
            e.chunk(c.start_line, c.end_line, &c.label, &c.text, c.hash);
        }
        e.symbols(&f.symbols);
    }
    e.vectors(snap.dim, snap.vectors.len());
    for (h, v) in &snap.vectors {
        e.vector(*h, v);
    }
    e.finish(model, root, saved_at)
}

/// Writes the `index.bin` payload record by record, so it can be built
/// from borrowed data without a [`Snapshot`]. Calls must follow the layout:
/// [`Encoder::new`] with the file count, then per file [`Encoder::file`],
/// its chunks and [`Encoder::symbols`], then [`Encoder::vectors`] and each
/// vector, then [`Encoder::finish`].
pub struct Encoder {
    p: Vec<u8>,
    files: usize,
    dim: usize,
    vectors: usize,
}

impl Encoder {
    pub fn new(files: usize) -> Encoder {
        let mut p = Vec::new();
        put_u64(&mut p, files as u64);
        Encoder {
            p,
            files,
            dim: 0,
            vectors: 0,
        }
    }

    /// A file record's header; `chunks` chunk records follow.
    pub fn file(
        &mut self,
        path: &str,
        lang: &str,
        mtime_ns: u64,
        size: u64,
        skipped_secrets: u32,
        chunks: usize,
    ) {
        let p = &mut self.p;
        put_str(p, path);
        put_str(p, lang);
        put_u64(p, mtime_ns);
        put_u64(p, size);
        put_u64(p, u64::from(skipped_secrets));
        put_u64(p, chunks as u64);
    }

    pub fn chunk(
        &mut self,
        start_line: usize,
        end_line: usize,
        label: &str,
        text: &str,
        hash: u128,
    ) {
        let p = &mut self.p;
        put_u64(p, start_line as u64);
        put_u64(p, end_line as u64);
        put_str(p, label);
        put_str(p, text);
        p.extend_from_slice(&hash.to_le_bytes());
    }

    /// The file's symbols, ending its record.
    pub fn symbols(&mut self, symbols: &[Symbol]) {
        let p = &mut self.p;
        put_u64(p, symbols.len() as u64);
        for s in symbols {
            put_str(p, &s.name);
            put_str(p, &s.kind);
            match &s.container {
                Some(c) => {
                    p.push(1);
                    put_str(p, c);
                }
                None => p.push(0),
            }
            for n in [s.start_line, s.end_line, s.start_byte, s.end_byte] {
                put_u64(p, n as u64);
            }
        }
    }

    /// The embedding table's header; `count` vectors follow.
    pub fn vectors(&mut self, dim: usize, count: usize) {
        self.dim = dim;
        self.vectors = count;
        put_u64(&mut self.p, dim as u64);
        put_u64(&mut self.p, count as u64);
    }

    /// One embedding, truncated to the table's dimension.
    pub fn vector(&mut self, hash: u128, v: &[f32]) {
        self.p.extend_from_slice(&hash.to_le_bytes());
        for x in v.iter().take(self.dim) {
            self.p.extend_from_slice(&x.to_le_bytes());
        }
    }

    /// The whole file: magic, version, manifest, payload.
    pub fn finish(self, model: &str, root: &str, saved_at: u64) -> Vec<u8> {
        let p = self.p;
        let manifest = Manifest {
            format: FORMAT_VERSION,
            model: model.to_string(),
            root: root.to_string(),
            saved_at,
            payload_len: p.len() as u64,
            checksum: checksum(&p),
            files: self.files,
            vectors: self.vectors,
        };
        let m = serde_json::to_vec(&manifest).unwrap_or_default();
        let mut out = Vec::with_capacity(16 + m.len() + p.len());
        out.extend_from_slice(MAGIC);
        out.extend_from_slice(&FORMAT_VERSION.to_le_bytes());
        out.extend_from_slice(&(m.len() as u32).to_le_bytes());
        out.extend_from_slice(&m);
        out.extend_from_slice(&p);
        out
    }
}

/// Parses and checks an `index.bin`.
pub fn decode(b: &[u8], model: &str) -> Result<Snapshot, String> {
    let mut r = Reader { b, at: 0 };
    if r.take(8)? != MAGIC {
        return Err("not an index file".into());
    }
    let version = u32::from_le_bytes(r.take(4)?.try_into().map_err(|_| "short")?);
    if version != FORMAT_VERSION {
        return Err(format!("format version {version}, want {FORMAT_VERSION}"));
    }
    let mlen = u32::from_le_bytes(r.take(4)?.try_into().map_err(|_| "short")?) as usize;
    let m: Manifest =
        serde_json::from_slice(r.take(mlen)?).map_err(|e| format!("bad manifest: {e}"))?;
    let payload = &b[r.at..];
    if m.format != FORMAT_VERSION || m.payload_len != payload.len() as u64 {
        return Err("truncated".into());
    }
    if m.checksum != checksum(payload) {
        return Err("checksum mismatch".into());
    }
    if m.model != model {
        return Err(format!("built with model {}", m.model));
    }
    let mut r = Reader { b: payload, at: 0 };
    let nfiles = r.count()?;
    let mut files = Vec::with_capacity(nfiles.min(1 << 20));
    for _ in 0..nfiles {
        let path = r.str()?;
        let lang = r.str()?;
        let mtime_ns = r.u64()?;
        let size = r.u64()?;
        let skipped_secrets = r.u64()? as u32;
        let nchunks = r.count()?;
        let mut chunks = Vec::with_capacity(nchunks.min(1 << 16));
        for _ in 0..nchunks {
            chunks.push(CachedChunk {
                start_line: r.u64()? as usize,
                end_line: r.u64()? as usize,
                label: r.str()?,
                text: r.str()?,
                hash: r.u128()?,
            });
        }
        let nsyms = r.count()?;
        let mut symbols = Vec::with_capacity(nsyms.min(1 << 16));
        for _ in 0..nsyms {
            let name = r.str()?;
            let kind = r.str()?;
            let container = match r.take(1)?[0] {
                0 => None,
                _ => Some(r.str()?),
            };
            symbols.push(Symbol {
                name,
                kind,
                container,
                start_line: r.u64()? as usize,
                end_line: r.u64()? as usize,
                start_byte: r.u64()? as usize,
                end_byte: r.u64()? as usize,
            });
        }
        files.push(CachedFile {
            path,
            lang,
            mtime_ns,
            size,
            skipped_secrets,
            chunks,
            symbols,
        });
    }
    let dim = r.count()?;
    let nvec = r.count()?;
    let mut vectors = Vec::with_capacity(nvec.min(1 << 20));
    for _ in 0..nvec {
        let h = r.u128()?;
        let raw = r.take(dim * 4)?;
        let v = raw
            .chunks_exact(4)
            .map(|c| f32::from_le_bytes([c[0], c[1], c[2], c[3]]))
            .collect();
        vectors.push((h, v));
    }
    if r.at != payload.len() {
        return Err("trailing bytes".into());
    }
    Ok(Snapshot {
        files,
        dim,
        vectors,
    })
}

fn put_u64(p: &mut Vec<u8>, n: u64) {
    p.extend_from_slice(&n.to_le_bytes());
}

fn put_str(p: &mut Vec<u8>, s: &str) {
    put_u64(p, s.len() as u64);
    p.extend_from_slice(s.as_bytes());
}

struct Reader<'a> {
    b: &'a [u8],
    at: usize,
}

impl<'a> Reader<'a> {
    fn take(&mut self, n: usize) -> Result<&'a [u8], String> {
        let end = self
            .at
            .checked_add(n)
            .filter(|e| *e <= self.b.len())
            .ok_or("truncated")?;
        let s = &self.b[self.at..end];
        self.at = end;
        Ok(s)
    }

    fn u64(&mut self) -> Result<u64, String> {
        Ok(u64::from_le_bytes(
            self.take(8)?.try_into().map_err(|_| "short")?,
        ))
    }

    fn u128(&mut self) -> Result<u128, String> {
        Ok(u128::from_le_bytes(
            self.take(16)?.try_into().map_err(|_| "short")?,
        ))
    }

    /// A count, sanity-checked against the bytes left.
    fn count(&mut self) -> Result<usize, String> {
        let n = self.u64()?;
        if n > self.b.len() as u64 {
            return Err("bad count".into());
        }
        Ok(n as usize)
    }

    fn str(&mut self) -> Result<String, String> {
        let n = self.count()?;
        String::from_utf8(self.take(n)?.to_vec()).map_err(|_| "bad string".into())
    }
}

/// One workspace directory under the cache parent.
#[derive(Debug)]
struct Workspace {
    dir: PathBuf,
    size: u64,
    opened: u64,
}

fn dir_size(dir: &Path) -> u64 {
    let Ok(rd) = fs::read_dir(dir) else {
        return 0;
    };
    rd.flatten()
        .map(|e| match e.file_type() {
            Ok(t) if t.is_dir() => dir_size(&e.path()),
            Ok(t) if t.is_file() => e.metadata().map_or(0, |m| m.len()),
            _ => 0,
        })
        .sum()
}

fn opened_at(dir: &Path) -> u64 {
    if let Ok(s) = fs::read_to_string(dir.join(OPENED_FILE))
        && let Ok(n) = s.trim().parse()
    {
        return n;
    }
    fs::metadata(dir)
        .and_then(|m| m.modified())
        .ok()
        .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
        .map_or(0, |d| d.as_secs())
}

/// Deletes a workspace directory unless another engine holds its lock.
fn evict_one(dir: &Path) -> bool {
    let lock = OpenOptions::new()
        .create(true)
        .truncate(false)
        .write(true)
        .open(dir.join(LOCK_FILE));
    let Ok(lock) = lock else { return false };
    if lock.try_lock().is_err() {
        return false;
    }
    // Hold the lock while deleting, so no engine starts writing here.
    let ok = fs::remove_dir_all(dir).is_ok();
    drop(lock);
    ok
}

/// Evicts workspace caches under `parent` (other than `own`): those not
/// opened within `max_age` of `now`, then the least recently opened until
/// the total size is at most `max_total`. Workspaces whose writer lock is
/// held are skipped. Returns the evicted directories.
pub fn evict(
    parent: &Path,
    own: &Path,
    now: SystemTime,
    max_total: u64,
    max_age: Duration,
) -> Vec<PathBuf> {
    let Ok(rd) = fs::read_dir(parent) else {
        return Vec::new();
    };
    let now = now.duration_since(UNIX_EPOCH).map_or(0, |d| d.as_secs());
    let mut all: Vec<Workspace> = rd
        .flatten()
        .filter(|e| e.file_type().is_ok_and(|t| t.is_dir()))
        .map(|e| {
            let dir = e.path();
            Workspace {
                size: dir_size(&dir),
                opened: opened_at(&dir),
                dir,
            }
        })
        .collect();
    let mut total: u64 = all.iter().map(|w| w.size).sum();
    all.sort_by_key(|w| w.opened);
    let mut evicted = Vec::new();
    for w in &all {
        if w.dir == own {
            continue;
        }
        let stale = now.saturating_sub(w.opened) > max_age.as_secs();
        if (stale || total > max_total) && evict_one(&w.dir) {
            total = total.saturating_sub(w.size);
            evicted.push(w.dir.clone());
        }
    }
    evicted
}
