//! What a row shows when its transcript could not be looked up: the port of
//! `carried` in `holds.go` and the part of `readFound` before the file is read.
//! The cases are `contracts/v1/collector/lookup.json`.

use std::collections::BTreeMap;

/// How long a reading outlasts its transcript's lookup, in seconds. A session
/// can have been restarted since, so it cannot stand for good.
const CARRY_SECONDS: i64 = 120;

/// The context a row shows; zero is not known.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Reading {
    pub tokens: i64,
    pub at: i64,
    pub window: i64,
}

/// Since when each row's lookup has not been made. It is not stored, so a
/// restarted collector starts anew.
#[derive(Default)]
pub struct Unlooked(BTreeMap<String, i64>);

impl Unlooked {
    /// What the row `id` starts from at `now`. `made` is false where its
    /// transcript could not be looked up; where it was, nothing of `prev`
    /// stands, and the caller reads what it found. `configured` is the window
    /// the inventory gives the row, or zero.
    pub fn start(
        &mut self,
        id: &str,
        made: bool,
        prev: Reading,
        configured: i64,
        now: i64,
    ) -> Reading {
        let nothing = Reading {
            window: configured,
            ..Reading::default()
        };
        if made {
            self.0.remove(id);
            return nothing;
        }
        let since = *self.0.entry(id.into()).or_insert(now);
        if now.saturating_sub(since) >= CARRY_SECONDS {
            return nothing;
        }
        Reading {
            window: if prev.window > 0 {
                prev.window
            } else {
                configured
            },
            ..prev
        }
    }
}
