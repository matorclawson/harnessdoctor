//! One look of the collector: tmux listed, rows placed and judged against the
//! process table, and the screens of the panes they are then in read. It is
//! `batchPanes` and `observed` of the Go program, put together from `capture`
//! and `liveness`. The cases are `contracts/v1/collector/observed.json`.
//!
//! One difference: the process table is read at every look that has rows and
//! either lists tmux or finds no server, where Go reads it only when a row could
//! be changed by it. A tmux that fails otherwise has it read by neither.

use std::collections::BTreeMap;
use std::time::Instant;

use crate::capture::{self, Tmux};
use crate::follow::Entry;
use crate::liveness::{judge, Judged, Sampled, Sweep};
use crate::screen::Rule;
use crate::sweep::Swept;
use crate::Process;

#[derive(Debug, Default)]
pub struct Observed {
    pub paths: BTreeMap<String, String>,
    /// Every row by its ID.
    pub rows: BTreeMap<String, Judged>,
    /// The panes tmux listed, empty where it listed none.
    pub panes: BTreeMap<String, Sampled>,
    /// Why tmux could not be listed, as a rule, and empty where it was.
    pub problem: &'static str,
    /// What tmux said of that, and of the first screen it could not capture.
    /// Both are for this machine's log only: they can name a socket path.
    pub detail: String,
    pub capture_detail: String,
}

fn sampled(panes: &BTreeMap<String, Swept>) -> BTreeMap<String, Sampled> {
    panes
        .iter()
        .map(|(id, p)| (id.clone(), p.pane.clone()))
        .collect()
}

/// What the collector would report of `rows` at `at`. `processes` gives the
/// process table, or nothing where it could not be read. tmux is done with by
/// `until`.
pub fn observe(
    rows: &[Entry],
    tmux: &Tmux,
    rules: &[Rule],
    processes: impl FnOnce() -> Option<Vec<Process>>,
    at: i64,
    until: Instant,
) -> Observed {
    observe_with(rows, tmux, rules, processes, at, until, &|_, _| {})
}
pub fn observe_with(
    rows: &[Entry],
    tmux: &Tmux,
    rules: &[Rule],
    processes: impl FnOnce() -> Option<Vec<Process>>,
    at: i64,
    until: Instant,
    refine: &dyn Fn(&mut Swept, &[u8]),
) -> Observed {
    observe_via(
        rows,
        tmux,
        rules,
        processes,
        at,
        until,
        refine,
        &mut |_, _| None,
    )
}
pub fn observe_via(
    rows: &[Entry],
    tmux: &Tmux,
    rules: &[Rule],
    processes: impl FnOnce() -> Option<Vec<Process>>,
    at: i64,
    until: Instant,
    refine: &dyn Fn(&mut Swept, &[u8]),
    pipe: &mut capture::Pipe<'_>,
) -> Observed {
    if rows.is_empty() {
        return Observed::default();
    }
    let mut read = Some(processes);
    let mut table = None;
    let taken = capture::take_via(
        tmux,
        rules,
        |server, panes| {
            table = read.take().and_then(|read| read());
            // Where each row is does not depend on what the screens say.
            let judged = judge(
                rows,
                &Sweep {
                    available: true,
                    problem: "",
                    server,
                    panes: sampled(panes),
                    processes: table.as_deref(),
                },
                at,
            );
            rows.iter()
                .map(|e| judged[&e.row.id].pane.clone())
                .collect()
        },
        until,
        refine,
        pipe,
    );
    let (sweep, detail, capture_detail) = match &taken {
        Ok(taken) => (
            Sweep {
                available: true,
                problem: "",
                server: &taken.server,
                panes: sampled(&taken.panes),
                processes: table.as_deref(),
            },
            String::new(),
            taken.capture_detail.clone(),
        ),
        Err(refused) => {
            // With no tmux at all, the processes still tell of seats that need
            // no pane.
            if refused.no_server {
                table = read.take().and_then(|read| read());
            }
            (
                Sweep {
                    available: false,
                    problem: refused.problem,
                    server: "",
                    panes: BTreeMap::new(),
                    processes: table.as_deref(),
                },
                refused.detail.clone(),
                String::new(),
            )
        }
    };
    Observed {
        paths: taken
            .as_ref()
            .map(|t| {
                t.panes
                    .iter()
                    .map(|(k, v)| (k.clone(), v.path.clone()))
                    .collect()
            })
            .unwrap_or_default(),
        rows: judge(rows, &sweep, at),
        panes: sweep.panes,
        problem: taken.as_ref().err().map_or("", |refused| refused.problem),
        detail,
        capture_detail,
    }
}
