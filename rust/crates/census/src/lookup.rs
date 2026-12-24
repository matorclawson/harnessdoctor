//! What a row shows when its transcript could not be looked up: the port of
//! `carried` in `holds.go` and the part of `readFound` that keeps a reading.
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
    /// What the last lookup that was made read, until it is dropped for good.
    reading: Reading,
}

impl Row {
    /// Notes what runs now, and whether that is another session than before.
    fn runs(&mut self, session: Option<&str>) -> bool {
        let Some(session) = session else {
            return false;
        };
        self.session
            .replace(session.into())
            .is_some_and(|before| before != session)
    }
}

/// What is held of each row between sweeps. It is not stored, so a restarted
/// collector starts anew. The readings are held here and not taken back from the
/// caller, so that a dropped one cannot return.
///
/// `session` names what runs in the row, such as a harness's process and start
/// time, or nothing where that cannot be told.
#[derive(Default)]
pub struct Unlooked(BTreeMap<String, Row>);

impl Unlooked {
    /// A lookup of the row's transcript was made. `reading` is what it read,
    /// all zero where it found nothing.
    pub fn found(&mut self, id: &str, session: Option<&str>, reading: Reading) {
        let row = self.0.entry(id.into()).or_default();
        row.runs(session);
        row.since = None;
        row.reading = reading;
    }

    /// What the row shows at `now`, its lookup not having been made.
    /// `configured` is the window the inventory gives the row, or zero.
    pub fn missed(
        &mut self,
        id: &str,
        session: Option<&str>,
        configured: i64,
        now: Instant,
    ) -> Reading {
        let row = self.0.entry(id.into()).or_default();
        let replaced = row.runs(session);
        let since = *row.since.get_or_insert(now);
        // A time before the first failure measures nothing.
        let held = now.checked_duration_since(since);
        if replaced || held.is_none_or(|held| held >= CARRY) {
            row.reading = Reading::default();
        }
        let window = row.reading.window;
        Reading {
            window: if window > 0 { window } else { configured },
            ..row.reading
        }
    }
}
