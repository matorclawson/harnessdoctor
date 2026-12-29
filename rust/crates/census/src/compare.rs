//! How the collector's reading of each row is set against the census: `compare`
//! and `unexpected` of `compare.go`, and `sweep`, which reads the rows as
//! `compareCommand` does. What a row's transcript says is not read here. The
//! cases are `contracts/v1/collector/compare.json` and `compare-run.json`.

use std::collections::{BTreeMap, BTreeSet};
use std::time::Instant;

use crate::capture::Tmux;
use crate::follow::Entry;
use crate::places::Row;
use crate::screen::Rule;
use crate::{discovery, inventory, is_job, observe, Process, Report};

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

/// Where and how one sweep looks.
pub struct Looking<'a> {
    pub tmux: Tmux<'a>,
    pub rules: &'a [Rule],
    /// This machine's name, for a row discovery adds to an empty inventory.
    pub host: &'a str,
    /// Unix seconds.
    pub at: i64,
    /// tmux is done with by then.
    pub until: Instant,
}

/// Sweeps the rows of `source`, the text of an inventory, with those discovery
/// finds where it is on, and sets them against `report`. There is no conclusion
/// where the inventory has no rows, or tmux or the process table cannot be
/// read. Stricter than Go, which goes on without a table when no row needs it.
pub fn sweep(
    source: &[u8],
    looking: &Looking,
    processes: impl FnMut() -> Option<Vec<Process>>,
    report: &Report,
) -> Result<Vec<Compared>, String> {
    look(source, looking, processes, report).map(|swept| swept.compared)
}

/// A sweep with what it saw, for whoever reads the rows' transcripts.
pub struct Sweeping {
    pub compared: Vec<Compared>,
    /// The rows swept, those discovery added among them.
    pub rows: Vec<Entry>,
    pub seen: observe::Observed,
}

/// As [`sweep`].
pub fn look(
    source: &[u8],
    looking: &Looking,
    mut processes: impl FnMut() -> Option<Vec<Process>>,
    report: &Report,
) -> Result<Sweeping, String> {
    let (mut rows, discover) = inventory::load(source)?;
    if discover {
        let found = discovery::look(
            &rows,
            &looking.tmux,
            &mut processes,
            looking.host,
            looking.until,
        )
        .map_err(|_| "no conclusion: the machine could not be looked at as the collector looks")?;
        rows.extend(found.keep);
        rows.extend(found.passing);
    }
    let mut unread = false;
    let seen = observe::observe(
        &rows,
        &looking.tmux,
        looking.rules,
        || {
            let table = processes();
            unread = table.is_none();
            table
        },
        looking.at,
        looking.until,
    );
    if rows.is_empty() || !seen.problem.is_empty() || unread {
        return Err("no conclusion: tmux or the process table could not be read".into());
    }
    let observed: Vec<Observed> = rows
        .iter()
        .map(|e| {
            let judged = seen.rows.get(&e.row.id);
            Observed {
                row: &e.row,
                state: judged.map_or("", |j| &j.state),
                rule: judged.map_or("", |j| &j.rule),
            }
        })
        .collect();
    let compared = compare(&observed, report);
    Ok(Sweeping {
        compared,
        rows,
        seen,
    })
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
