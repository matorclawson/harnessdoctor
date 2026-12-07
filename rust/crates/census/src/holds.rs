//! What is kept of a session that cannot be read at present, so that its time in
//! state does not start again when it can: the decisions of `holds.go`, without
//! its file. The cases are `contracts/v1/collector/times.json`.

use std::collections::{HashMap, HashSet};

use crate::derive::Seat;

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Held {
    pub state: String,
    pub hash: String,
    pub since: i64,
}

#[derive(Debug, Default)]
pub struct Holds {
    /// What is kept across a restart.
    pub kept: HashMap<String, Held>,
    /// Sessions this process has read.
    read: HashSet<String>,
}

/// Rules that say the pane could not be read, not what it showed.
fn unreadable(rule: &str) -> bool {
    matches!(
        rule,
        "pane.unavailable" | "capture.unavailable" | "pane.ambiguous"
    ) || rule.starts_with("tmux.")
}

impl Holds {
    /// The holds of a new process, given what an earlier one kept.
    pub fn new(kept: HashMap<String, Held>) -> Holds {
        Holds {
            kept,
            read: HashSet::new(),
        }
    }

    /// Keeps what `prev` was when `s` cannot be read, and gives `s` its earlier
    /// time back when it can be and shows the same screen in the same state.
    /// Last activity does not go back while this process runs.
    pub fn settle(&mut self, id: &str, prev: &Seat, s: &mut Seat) {
        if self.read.contains(id) {
            s.activity = s.activity.max(prev.activity.min(s.at));
        }
        if unreadable(&s.rule) {
            if !self.kept.contains_key(id) && prev.at != 0 && !unreadable(&prev.rule) {
                let held = Held {
                    state: prev.state.clone(),
                    hash: prev.hash.clone(),
                    since: prev.since,
                };
                self.kept.insert(id.to_string(), held);
            }
            return;
        }
        self.read.insert(id.to_string());
        let Some(k) = self.kept.get(id) else { return };
        if prev.at != 0 && !unreadable(&prev.rule) {
            // Left from before a reading that was stored.
            self.kept.remove(id);
        } else if k.state == s.state && k.hash == s.hash {
            s.since = k.since;
        }
    }

    /// Forgets what was kept for a session whose reading is now stored.
    pub fn committed(&mut self, id: &str, s: &Seat) {
        if !unreadable(&s.rule) {
            self.kept.remove(id);
        }
    }
}
