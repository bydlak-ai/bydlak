//! Indexing failures. The engine retries a panicking initial index a few
//! times, then reports the failure in `bydlak/status` with the panic's
//! message and source location, for the user to paste into a bug report.
//! Bydlak removes paths and names from it before showing it.

use std::any::Any;
use std::panic;
use std::sync::{Mutex, Once};

static LAST_LOCATION: Mutex<Option<String>> = Mutex::new(None);
static HOOK: Once = Once::new();

/// Records each panic's source location, then runs the default hook, which
/// still prints the panic to stderr.
pub fn install_hook() {
    HOOK.call_once(|| {
        let default = panic::take_hook();
        panic::set_hook(Box::new(move |info| {
            if let Some(l) = info.location() {
                let at = format!("{}:{}:{}", l.file(), l.line(), l.column());
                *LAST_LOCATION.lock().unwrap_or_else(|p| p.into_inner()) = Some(at);
            }
            default(info);
        }));
    });
}

/// The source location of the most recent panic in this process.
pub fn last_location() -> Option<String> {
    LAST_LOCATION
        .lock()
        .unwrap_or_else(|p| p.into_inner())
        .clone()
}

/// The message a panic carried.
pub fn message(payload: &(dyn Any + Send)) -> String {
    if let Some(s) = payload.downcast_ref::<&str>() {
        (*s).to_string()
    } else if let Some(s) = payload.downcast_ref::<String>() {
        s.clone()
    } else {
        "panic without a message".to_string()
    }
}
