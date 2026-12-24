//! What a row shows when its transcript could not be looked up: the port of
//! `carried` in `holds.go` and the part of `readFound` before the file is read.
//! The cases are `contracts/v1/collector/lookup.json`.
//!
//! One addition to Go: a reading goes at once when the caller can tell that
//! another session runs in the row. A replacement it cannot tell of is bounded
//! by time alone.
//!
//! That time is monotonic, so setting the clock does not stretch it. Time the
//! machine sleeps may not count: nothing starts a session then.

use std::collections::BTreeMap;
use std::time::{Duration, Instant};

/// How long a reading outlasts its transcript's lookup. A session
/// can have been restarted since, so it cannot stand for good.
const CARRY: Duration = Duration::from_secs(120);

/// The context a row shows; zero is not known.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Reading {
    pub tokens: i64,
    pub at: i64,
    pub window: i64,
}

#[derive(Default)]
struct Row {
    /// What ran in the row when the caller last could tell.
    session: Option<String>,
    /// Since when its lookup has not been made.
    since: Option<Instant>,
}

/// What is held of each row between sweeps. It is not stored, so a restarted
/// collector starts anew.
#[derive(Default)]
pub struct Unlooked(BTreeMap<String, Row>);

impl Unlooked {
    /// What the row `id` starts from at `now`. `made` is false where its
    /// transcript could not be looked up; where it was, nothing of `prev`
    /// stands, and the caller reads what it found. `session` names what runs in
    /// the row, such as a harness's process and start time, or nothing where
    /// that cannot be told. `configured` is the window the inventory gives the
    /// row, or zero.
    pub fn start(
        &mut self,
        id: &str,
        made: bool,
        session: Option<&str>,
        prev: Reading,
        configured: i64,
        now: Instant,
    ) -> Reading {
        let nothing = Reading {
            window: configured,
            ..Reading::default()
        };
        let row = self.0.entry(id.into()).or_default();
        let replaced = session
            .zip(row.session.as_deref())
            .is_some_and(|(now, then)| now != then);
        if let Some(session) = session {
            row.session = Some(session.into());
        }
        if made {
            row.since = None;
            return nothing;
        }
        let since = *row.since.get_or_insert(now);
        // A time before the first failure measures nothing.
        let held = now.checked_duration_since(since);
        if replaced || held.is_none_or(|held| held >= CARRY) {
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
