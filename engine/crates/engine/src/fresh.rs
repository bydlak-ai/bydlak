//! Freshness (KTD15): Bydlak's own change signals plus timed re-checks.
//!
//! - `bydlak/changed {paths}` re-indexes those paths before replying.
//! - `bydlak/changed {rescan: true}` marks a pending mtime and size scan,
//!   run before the next query.
//! - A background scan runs every [`SCAN_EVERY`] while the workspace is
//!   open, which bounds how stale outside edits can be.
//! - Each query re-checks the files of its hits when they were last checked
//!   more than [`COOLDOWN`] ago.
//!
//! There is no file watcher. Time comes from a [`Clock`], so tests can move
//! it by hand.

use std::sync::Mutex;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

pub const SCAN_EVERY: Duration = Duration::from_secs(30);
pub const COOLDOWN: Duration = Duration::from_secs(2);
/// How often a dirty in-memory index is written to the disk cache.
pub const SAVE_EVERY: Duration = Duration::from_secs(30);

/// A monotonic clock, as time since an arbitrary origin.
pub trait Clock: Send + Sync {
    fn now(&self) -> Duration;
}

/// The real clock.
pub struct SystemClock(Instant);

impl Default for SystemClock {
    fn default() -> Self {
        SystemClock(Instant::now())
    }
}

impl Clock for SystemClock {
    fn now(&self) -> Duration {
        self.0.elapsed()
    }
}

/// A clock tests move by hand.
#[derive(Default)]
pub struct ManualClock(Mutex<Duration>);

impl ManualClock {
    pub fn advance(&self, by: Duration) {
        *self.0.lock().unwrap_or_else(|p| p.into_inner()) += by;
    }
}

impl Clock for ManualClock {
    fn now(&self) -> Duration {
        *self.0.lock().unwrap_or_else(|p| p.into_inner())
    }
}

/// When the last scan ran and whether one is pending.
#[derive(Default)]
pub struct Fresh {
    last_scan: Mutex<Duration>,
    last_save: Mutex<Duration>,
    pending: AtomicBool,
}

impl Fresh {
    /// Marks a scan to run before the next query.
    pub fn request(&self) {
        self.pending.store(true, Ordering::SeqCst);
    }

    pub fn pending(&self) -> bool {
        self.pending.load(Ordering::SeqCst)
    }

    /// Takes the pending flag.
    pub fn take(&self) -> bool {
        self.pending.swap(false, Ordering::SeqCst)
    }

    pub fn scanned(&self, now: Duration) {
        *self.last_scan.lock().unwrap_or_else(|p| p.into_inner()) = now;
    }

    /// Reports whether the background scan is due.
    pub fn scan_due(&self, now: Duration) -> bool {
        now.saturating_sub(*self.last_scan.lock().unwrap_or_else(|p| p.into_inner())) >= SCAN_EVERY
    }

    pub fn saved(&self, now: Duration) {
        *self.last_save.lock().unwrap_or_else(|p| p.into_inner()) = now;
    }

    pub fn save_due(&self, now: Duration) -> bool {
        now.saturating_sub(*self.last_save.lock().unwrap_or_else(|p| p.into_inner())) >= SAVE_EVERY
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn scan_is_due_every_thirty_seconds() {
        let clock = ManualClock::default();
        let f = Fresh::default();
        f.scanned(clock.now());
        clock.advance(Duration::from_secs(29));
        assert!(!f.scan_due(clock.now()));
        clock.advance(Duration::from_secs(1));
        assert!(f.scan_due(clock.now()));
        f.request();
        assert!(f.pending());
        assert!(f.take());
        assert!(!f.pending());
    }
}
