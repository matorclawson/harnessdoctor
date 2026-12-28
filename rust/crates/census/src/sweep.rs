//! One `list-panes -a` of the collector's sweep, read: `parseSweep` of
//! `panes.go`. `capture` runs tmux and reads the screens.
//!
//! One difference: a session name or path that is not UTF-8 is read with each
//! such byte replaced, where Go keeps the bytes.

use std::collections::BTreeMap;

use crate::go::atoi;
use crate::liveness::Sampled;

/// The format to ask tmux for.
pub const FORMAT: &str = "#{pane_id}\t#{pane_dead}\t#{pane_pid}\t#{window_activity}\t#{window_panes}\t#{pid}.#{start_time}\t#{session_name}\t#{pane_current_path}";

/// A pane as listed, its screen not yet read.
#[derive(Debug)]
pub struct Swept {
    pub pane: Sampled,
    pub path: String,
    /// The model and reasoning level each status line form shows, both empty
    /// until the screen is read and where it shows none.
    pub agy: (String, String),
    pub codex: (String, String),
}

fn exact_pane(id: &[u8]) -> bool {
    id.strip_prefix(b"%")
        .is_some_and(|n| !n.is_empty() && n.iter().all(u8::is_ascii_digit))
}

/// The tmux server and its panes by ID. Grouped sessions list a pane once each.
pub fn parse(listing: &[u8]) -> (String, BTreeMap<String, Swept>) {
    let text = |b: &[u8]| String::from_utf8_lossy(b).into_owned();
    let mut server = String::new();
    let mut panes: BTreeMap<String, Swept> = BTreeMap::new();
    for line in listing.split(|&b| b == b'\n') {
        let fields: Vec<&[u8]> = line.splitn(8, |&b| b == b'\t').collect();
        let &[id, dead, pid, activity, window_panes, of, session, path] = &fields[..] else {
            continue;
        };
        if !exact_pane(id) {
            continue;
        }
        server = text(of);
        panes
            .entry(text(id))
            .and_modify(|p| p.pane.sessions.push(text(session)))
            .or_insert_with(|| Swept {
                pane: Sampled {
                    pid: atoi(pid).0,
                    dead: dead == b"1",
                    sessions: vec![text(session)],
                    state: "unknown".into(),
                    rule: "capture.unavailable".into(),
                    // A window's activity time speaks for a pane only when it
                    // is alone there.
                    activity: if window_panes == b"1" {
                        atoi(activity).0
                    } else {
                        0
                    },
                    ..Sampled::default()
                },
                path: text(path),
                agy: Default::default(),
                codex: Default::default(),
            });
    }
    (server, panes)
}
