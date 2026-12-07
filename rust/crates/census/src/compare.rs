//! The comparison of what the collector would report with what the census
//! finds, by session name: the port of `agrees` and `compare` in `compare.go`.
//! The cases are `contracts/v1/collector/agreement.json`.

use std::collections::{BTreeMap, BTreeSet};

use crate::places::Row;
use crate::sample::session_name;
use crate::{is_job, Report, Seat};

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Compared {
    pub name: Vec<u8>,
    /// The row's identifier; empty for a census seat with no row.
    pub row: String,
    /// The state the collector would report, or "no row".
    pub board: String,
    pub rule: String,
    /// The census's runner, or "absent".
    pub census: String,
    pub evidence: Vec<Vec<u8>>,
    pub agrees: bool,
}

/// What the collector reported of a row.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Seen {
    pub state: String,
    pub rule: String,
}

/// Whether a state on the board can be true of what the census found. The census
/// knows who runs, not what a running harness is doing.
pub fn agrees(state: &str, runner: &str) -> bool {
    match runner {
        "running" | "unclear" => !matches!(state, "gone" | "no-runner" | "no row"),
        "stopped" | "absent" => state == "gone",
        "no-runner" => state == "no-runner",
        // A helper is not a seat.
        "none" => state == "no row",
        _ => false,
    }
}

/// Whether a rule says the screen could not be read.
fn unreadable(rule: &str) -> bool {
    matches!(
        rule,
        "pane.unavailable" | "capture.unavailable" | "pane.ambiguous"
    ) || rule.starts_with("tmux.")
}

/// Matches the collector's observations to the census by session name.
pub fn compare(rows: &[Row], seen: &BTreeMap<String, Seen>, report: &Report) -> Vec<Compared> {
    let census: BTreeMap<&[u8], &Seat> = report.seats.iter().map(|s| (&s.name[..], s)).collect();
    let mut out = Vec::new();
    let mut listed: BTreeSet<&[u8]> = BTreeSet::new();
    for t in rows {
        let name = session_name(t).as_bytes();
        listed.insert(name);
        let found = census.get(name).copied();
        let (kind, runner, evidence) = match found {
            Some(c) => (c.kind, c.runner, c.evidence.clone()),
            None => ("", "absent", Vec::new()),
        };
        let s = seen.get(&t.id).cloned().unwrap_or_default();
        // The census no longer names a job whose session is gone.
        if (kind == "job" || found.is_none() && is_job(name))
            && (s.state == "gone" || s.state == "no-runner")
        {
            out.push(Compared {
                name: name.to_vec(),
                row: t.id.clone(),
                board: "no row".to_string(),
                census: runner.to_string(),
                evidence,
                agrees: runner != "running",
                ..Compared::default()
            });
            continue;
        }
        let agreed = agrees(&s.state, runner) && !(runner == "running" && unreadable(&s.rule))
            // A row listed for its listener alone claims no runner of a session of shells.
            || t.pane.is_empty() && s.state == "no-runner" && runner == "stopped";
        out.push(Compared {
            name: name.to_vec(),
            row: t.id.clone(),
            board: s.state,
            rule: s.rule,
            census: runner.to_string(),
            evidence,
            agrees: agreed,
        });
    }
    for c in &report.seats {
        if !listed.contains(&c.name[..]) {
            out.push(Compared {
                name: c.name.clone(),
                board: "no row".to_string(),
                census: c.runner.to_string(),
                evidence: c.evidence.clone(),
                agrees: agrees("no row", c.runner) || c.kind == "job" && c.runner != "running",
                ..Compared::default()
            });
        }
    }
    out.sort_by(|a, b| a.name.cmp(&b.name));
    out
}
