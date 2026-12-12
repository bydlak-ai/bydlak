//! Peak resident set size of this process, from `getrusage(2)`.

/// `struct rusage` on 64-bit macOS and Linux: two `timeval`s (16 bytes
/// each), then fourteen `long`s, the first of which is `ru_maxrss`.
#[cfg(unix)]
#[repr(C)]
struct Rusage {
    times: [i64; 4],
    longs: [i64; 14],
}

#[cfg(unix)]
unsafe extern "C" {
    fn getrusage(who: i32, usage: *mut Rusage) -> i32;
}

/// Peak RSS in bytes, or 0 where it cannot be read.
#[cfg(unix)]
pub fn max_rss_bytes() -> u64 {
    const RUSAGE_SELF: i32 = 0;
    let mut u = Rusage {
        times: [0; 4],
        longs: [0; 14],
    };
    // SAFETY: `u` is a valid, writable `struct rusage` for this target.
    if unsafe { getrusage(RUSAGE_SELF, &mut u) } != 0 {
        return 0;
    }
    let _ = u.times;
    let raw = u.longs[0].max(0) as u64;
    // macOS reports bytes, Linux kibibytes.
    if cfg!(target_os = "macos") {
        raw
    } else {
        raw * 1024
    }
}

#[cfg(not(unix))]
pub fn max_rss_bytes() -> u64 {
    0
}
