//! A session's reading set against the one before: when it was last active, how
//! long it has been in its state, and whether it is going round in circles. This
//! is the port of `derive` in `model.go` and of the times that `holds.go` keeps
//! through readings that fail; `contracts/v1/collector/times.json` is what both
//! must pass.
//!
//! The times are held here in memory. Keeping them across a restart of the
//! process is the caller's, with [`Holds::held`] and [`Holds::new`].

use std::collections::{BTreeMap, BTreeSet};

use crate::flags::{flag, Limits, Session, State};
use crate::mail::Mail;

/// One reading of a session. Times are Unix seconds; an `at` or `since` of zero
/// is none.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Reading {
    pub at: i64,
    pub state: String,
    pub rule: String,
    /// The screen's fingerprint, empty where no screen was read.
    pub hash: String,
    /// The last output tmux saw, zero or less where unknown.
    pub activity: i64,
    /// When the transcript last recorded usage, its tokens and their window.
    pub usage_at: i64,
    pub tokens: i64,
    pub window: i64,
    /// Which transcript that was read from, zero where none was.
    pub file: u64,
    /// Whether that reading began part way into the transcript.
    pub model_open: bool,
    pub mail: Option<Mail>,
    pub since: i64,
    /// Readings in a row that showed work and nothing new.
    pub repeats: i64,
}

#[derive(Clone, Copy, Debug)]
pub struct Config {
    pub limits: Limits,
    /// Unchanged readings of work that make it a loop.
    pub loop_samples: i64,
}

/// Fills in what `now` owes to `prev`, the reading before it, or the default
/// where there is none.
pub fn derive(prev: &Reading, now: Reading, config: &Config) -> Reading {
    let mut s = now;
    s.activity = if s.activity > 0 {
        // tmux's time of the last output, or the transcript's if later.
        s.activity.max(s.usage_at.min(s.at))
    } else if prev.at == 0 {
        // A first look says nothing about when the session was last busy.
        s.usage_at.min(s.at)
    } else if (!s.hash.is_empty() && !prev.hash.is_empty() && s.hash != prev.hash)
        || s.usage_at > prev.usage_at
    {
        s.at
    } else {
        prev.activity
    };
    if s.state == "working" && s.hash == prev.hash && s.usage_at == prev.usage_at {
        s.repeats = prev.repeats.wrapping_add(1);
    }
    let read_as = match s.state.as_str() {
        "idle-ok" => Some(State::Idle),
        "working" => Some(State::Working),
        "unknown" => Some(State::Unknown),
        _ => None,
    };
    if let Some(state) = read_as.filter(|_| !s.hash.is_empty()) {
        let session = Session {
            state,
            tokens: s.tokens,
            window: s.window,
            mail: s.mail,
            activity: s.activity,
        };
        let found = match flag(&session, s.at, &config.limits) {
            Some(flag) => Some((flag.state(), flag.rule())),
            None if state == State::Working && s.repeats >= config.loop_samples => {
                Some(("looping", "progress.unchanged"))
            }
            None if state == State::Unknown
                && !prev.hash.is_empty()
                && (prev.hash != s.hash || s.usage_at > prev.usage_at) =>
            {
                Some(("working", "activity.changed"))
            }
            None => None,
        };
        if let Some((state, rule)) = found {
            (s.state, s.rule) = (state.to_owned(), rule.to_owned());
        }
    }
    // An idle session whose transcript was read and holds no turn was cleared or
    // has just started: nothing is held in its context.
    if s.state == "idle-ok" && s.file != 0 && s.usage_at == 0 && s.tokens == 0 && !s.model_open {
        "context.empty".clone_into(&mut s.rule);
    }
    s.since = prev.since;
    if s.state != prev.state || s.since == 0 {
        s.since = s.at;
        // An idle session seen for the first time has been idle since its last
        // output.
        if prev.since == 0 && s.state == "idle-ok" && s.activity > 0 {
            s.since = s.activity;
        }
        // How long it has owed: since both the quiet and the wait had begun.
        if s.state == "idle-owing" {
            s.since = match s.mail {
                Some(mail) if s.activity > 0 && mail.oldest > 0 => s.activity.max(mail.oldest),
                _ => 0,
            };
        }
    }
    // A session can stay "idle" from one look to the next and yet have been at
    // work between them: its transcript records a later turn, or it is another
    // transcript, as after /clear or /new.
    if s.state == "idle-ok" && prev.state == "idle-ok" {
        if s.usage_at > prev.usage_at && s.usage_at > s.since {
            s.since = s.usage_at.min(s.at);
        } else if s.file != 0 && prev.file != 0 && s.file != prev.file {
            s.since = s.at;
        }
    }
    // Keep which transcript was last read through a look that found none, so
    // that the next one is compared with it. None of its figures are kept.
    if s.file == 0 {
        s.file = prev.file;
    }
    // Keep the last fingerprint through a reading of no screen, so that the next
    // one is compared with it and not counted as activity.
    if s.hash.is_empty() {
        s.hash.clone_from(&prev.hash);
    }
    s
}

/// Whether a rule says the session could not be read.
pub fn unreadable(rule: &str) -> bool {
    rule.starts_with("tmux.")
        || matches!(
            rule,
            "pane.unavailable"
                | "capture.unavailable"
                | "pane.ambiguous"
                | "processes.unavailable"
                | "observation.invalid"
        )
}

/// What a session was when it could last be read.
#[derive(Clone, Debug, PartialEq)]
pub struct Held {
    pub state: String,
    pub hash: String,
    pub since: i64,
}

/// The times of the sessions that cannot be read at present, so that "in state"
/// does not start again when they can.
#[derive(Debug, Default)]
pub struct Holds {
    held: BTreeMap<String, Held>,
    /// Sessions this process has read.
    read: BTreeSet<String>,
}

impl Holds {
    /// Starts with what an earlier process held.
    pub fn new(held: BTreeMap<String, Held>) -> Self {
        Holds {
            held,
            read: BTreeSet::new(),
        }
    }

    pub fn held(&self) -> &BTreeMap<String, Held> {
        &self.held
    }

    /// Keeps what `prev` was when `s` could not be read, and gives `s` its
    /// earlier time back when it can be and shows the same screen in the same
    /// state. The time is kept until [`Holds::committed`] says `s` was stored.
    ///
    /// Last activity does not go back while this process runs. At its first
    /// reading of a session, what tmux and the transcript say is believed over
    /// what an earlier process stored.
    pub fn settle(&mut self, id: &str, prev: &Reading, s: &mut Reading) {
        if self.read.contains(id) {
            s.activity = s.activity.max(prev.activity.min(s.at));
        }
        let stored = prev.at != 0 && !unreadable(&prev.rule);
        if unreadable(&s.rule) {
            if stored {
                self.held.entry(id.to_owned()).or_insert_with(|| Held {
                    state: prev.state.clone(),
                    hash: prev.hash.clone(),
                    since: prev.since,
                });
            }
            return;
        }
        self.read.insert(id.to_owned());
        match self.held.get(id) {
            // Left from before a reading that was stored.
            Some(_) if stored => {
                self.held.remove(id);
            }
            Some(k) if k.state == s.state && k.hash == s.hash => s.since = k.since,
            _ => {}
        }
    }

    /// Forgets what was held for a session whose reading is now stored.
    pub fn committed(&mut self, id: &str, s: &Reading) {
        if !unreadable(&s.rule) {
            self.held.remove(id);
        }
    }
}
