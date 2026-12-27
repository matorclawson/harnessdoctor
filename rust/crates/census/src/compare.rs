//! How the collector's reading of each row is set against the census: `compare`
//! and `unexpected` of `compare.go`. The sweep that reads the rows is not here.

use std::collections::{BTreeMap, BTreeSet};

use crate::places::Row;
use crate::{is_job, Report};

/// A row of the inventory and what the collector would report of it, both empty
/// where the sweep said nothing.
pub struct Observed<'a> {
    pub row: &'a Row,
    pub state: &'a str,
    pub rule: &'a str,
}

/// One name, as the board and the census have it.
#[derive(Debug, PartialEq)]
pub struct Compared {
    pub name: Vec<u8>,
    /// The inventory row, empty for a name only the census has.
    pub row: String,
    /// The state the collector would report, or "no row".
    pub board: String,
    pub rule: String,
    /// The census's runner, or "absent".
    pub census: &'static str,
    pub evidence: Vec<Vec<u8>>,
    pub agrees: bool,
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

/// Whether a rule says that the row could not be read.
fn unreadable(rule: &str) -> bool {
    matches!(
        rule,
        "pane.unavailable"
            | "capture.unavailable"
            | "pane.ambiguous"
            | "processes.unavailable"
            | "observation.invalid"
    ) || rule.starts_with("tmux.")
}

/// The name a row is known to the census by.
fn session_name(row: &Row) -> &str {
    [&row.session, &row.name]
        .into_iter()
        .find(|name| !name.is_empty())
        .unwrap_or(&row.id)
}

/// Matches the collector's observations to the census by session name, in name
/// order.
pub fn compare(observed: &[Observed], report: &Report) -> Vec<Compared> {
    let census: BTreeMap<&[u8], _> = report.seats.iter().map(|s| (&s.name[..], s)).collect();
    let mut listed = BTreeSet::new();
    let mut rows = Vec::new();
    for o in observed {
        let name = session_name(o.row).as_bytes();
        listed.insert(name);
        let seat = census.get(name);
        let runner = seat.map_or("absent", |s| s.runner);
        let mut compared = Compared {
            name: name.to_vec(),
            row: o.row.id.clone(),
            board: o.state.into(),
            rule: o.rule.into(),
            census: runner,
            evidence: seat.map_or_else(Vec::new, |s| s.evidence.clone()),
            agrees: false,
        };
        // The census no longer names a job whose session is gone.
        let job = seat.map_or_else(|| is_job(name), |s| s.kind == "job");
        if job && matches!(o.state, "gone" | "no-runner") {
            compared.board = "no row".into();
            compared.rule.clear();
            compared.agrees = runner != "running";
        } else {
            compared.agrees = agrees(o.state, runner)
                && !(runner == "running" && unreadable(o.rule))
                // A row listed for its listener alone claims no runner of a
                // session of shells.
                || o.row.pane.is_empty() && o.state == "no-runner" && runner == "stopped";
        }
        rows.push(compared);
    }
    for seat in report
        .seats
        .iter()
        .filter(|s| !listed.contains(&s.name[..]))
    {
        rows.push(Compared {
            name: seat.name.clone(),
            row: String::new(),
            board: "no row".into(),
            rule: String::new(),
            census: seat.runner,
            evidence: seat.evidence.clone(),
            agrees: agrees("no row", seat.runner) || seat.kind == "job" && seat.runner != "running",
        });
    }
    rows.sort_by(|a, b| a.name.cmp(&b.name));
    rows
}

/// The names that are not as someone who knows them said, in name order. The
/// census and the board read processes the same way, so this is what can catch
/// both being wrong.
pub fn unexpected<'a>(
    expected: &'a BTreeMap<Vec<u8>, Vec<u8>>,
    rows: &[Compared],
) -> Vec<&'a [u8]> {
    expected
        .iter()
        .filter(|(name, runner)| {
            !rows
                .iter()
                .any(|r| r.agrees && &r.name == *name && r.census.as_bytes() == runner.as_slice())
        })
        .map(|(name, _)| name.as_slice())
        .collect()
}
