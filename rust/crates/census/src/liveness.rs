//! What a sweep and the process table together say of each row: the port of
//! `judge` and `closed` in `panes.go` and of the sweep part of `paneFacts` in
//! `collect.go`. The cases are `contracts/v1/collector/liveness.json`.
//!
//! A row is called stopped only on the table's word, and one whose harness runs
//! in another pane of its session moves there.
//!
//! Listing tmux, reading the process table and reading screens are the
//! collector's and are not ported.

use std::collections::{BTreeMap, BTreeSet, VecDeque};

use crate::follow::Entry;
use crate::places::{locate, Listed, Place, Row};
use crate::{cli, listener_seat, take_census, Pane, Process, Tree};

/// A pane as a sweep read it.
#[derive(Clone, Debug, Default)]
pub struct Sampled {
    /// Its first process.
    pub pid: i64,
    pub dead: bool,
    /// The sessions that hold its window, in the order tmux gave them.
    pub sessions: Vec<String>,
    /// What its screen says.
    pub state: String,
    pub rule: String,
    pub hash: String,
    /// The last output tmux saw, zero where it does not speak for this pane.
    pub activity: i64,
}

/// One look at tmux and the processes.
pub struct Sweep<'a> {
    /// Whether tmux answered, and why it did not.
    pub available: bool,
    pub problem: &'a str,
    pub server: &'a str,
    pub panes: BTreeMap<String, Sampled>,
    /// Nothing where the process table could not be read.
    pub processes: Option<&'a [Process]>,
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Judged {
    pub state: String,
    pub rule: String,
    pub hash: String,
    pub pid: i64,
    pub activity: i64,
    /// The pane the row is now in.
    pub pane: String,
    /// What runs the row, which may not be what it was written for.
    pub cli: String,
    /// Its tmux session is gone, and nothing waits or runs for it.
    pub closed: bool,
    /// No pane can be taken for the row's, so none is looked in for its
    /// transcript.
    pub unplaced: bool,
}

fn runs_harness(cli: &str) -> bool {
    matches!(cli, "Codex" | "Claude Code" | "agy")
}

fn session_name(row: &Row) -> &str {
    [&row.session, &row.name]
        .into_iter()
        .find(|s| !s.is_empty())
        .unwrap_or(&row.id)
}

impl<'a> Tree<'a> {
    /// The harnesses from a pane's first process down, nearest first. What
    /// another seat's listener started is that seat's run and not the pane's,
    /// unless it belongs to another account.
    pub(crate) fn harnesses(&self, pid: i64, own: &[&str]) -> Vec<&'static str> {
        let mut found = Vec::new();
        let mut seen = BTreeSet::new();
        let mut queue = VecDeque::from([(pid, false)]);
        while let Some((pid, taken)) = queue.pop_front() {
            let Some(&p) = self.by_pid.get(&pid) else {
                continue;
            };
            if !seen.insert(pid) {
                continue;
            }
            let taken =
                taken || listener_seat(p).is_some_and(|s| !own.iter().any(|o| o.as_bytes() == s));
            if let Some(cli) = cli(p).filter(|_| !taken || p.foreign) {
                found.push(cli);
            }
            queue.extend(
                self.children
                    .get(&pid)
                    .into_iter()
                    .flatten()
                    .map(|c| (c.pid, taken)),
            );
        }
        found
    }
}

/// The seat names a row's pane answers to.
fn names_of<'a>(pane: &'a Sampled, row: &'a Row) -> Vec<&'a str> {
    let mut names = vec![row.id.as_str(), session_name(row)];
    names.extend(pane.sessions.iter().map(String::as_str));
    names
}

#[derive(Default)]
struct Judgement {
    places: BTreeMap<String, Place>,
    listening: BTreeSet<Vec<u8>>,
    /// Seats whose listener started a run outside every pane.
    headless: BTreeSet<Vec<u8>>,
    /// Panes whose harness has gone.
    exited: BTreeSet<String>,
    /// What runs each row, by its index.
    clis: Vec<String>,
}

impl Judgement {
    fn pane_of<'a>(&'a self, row: &'a Row) -> &'a str {
        self.places.get(&row.id).map_or(&row.pane, |p| &p.pane)
    }

    fn judge(&mut self, rows: &[Entry], sweep: &Sweep, table: &[Process]) {
        let census_panes: Vec<Pane> = sweep
            .panes
            .iter()
            .map(|(id, p)| Pane {
                session: p
                    .sessions
                    .first()
                    .map_or_else(Vec::new, |s| s.clone().into()),
                pane: id.clone().into(),
                pid: p.pid,
                dead: p.dead,
                socket: Vec::new(),
            })
            .collect();
        for h in take_census(table, &census_panes).headless {
            if !h.seat.is_empty() {
                self.headless.insert(h.seat);
            }
        }
        self.listening = table
            .iter()
            .filter_map(listener_seat)
            .map(<[u8]>::to_vec)
            .collect();
        let tree = Tree::of(table);
        let quiet = |session: &str| {
            sweep.panes.values().all(|p| {
                p.dead || !p.sessions.iter().any(|s| s == session) || tree.only_shells(p.pid)
            })
        };
        let mut claimed: BTreeSet<String> = rows
            .iter()
            .filter_map(|e| match self.places.get(&e.row.id) {
                Some(p) if !p.pane.is_empty() => Some(p.pane.clone()),
                _ => e.row.followed.then(|| e.row.pane.clone()),
            })
            .collect();
        // A row follows what runs in its own pane: its seat may have been
        // restarted in another harness. Another pane of the session is not
        // taken for the row on the strength of another harness.
        for (i, e) in rows.iter().enumerate() {
            let rule = self.places.get(&e.row.id).map_or("", |p| p.rule);
            if !runs_harness(&e.cli) || !rule.is_empty() {
                continue;
            }
            let own = sweep.panes.get(self.pane_of(&e.row)).filter(|p| !p.dead);
            let found = own.map(|p| tree.harnesses(p.pid, &names_of(p, &e.row)));
            if let Some(&found) = found.as_ref().and_then(|f| f.first()) {
                found.clone_into(&mut self.clis[i]);
            }
        }
        for (i, e) in rows.iter().enumerate() {
            let row = &e.row;
            let cli = self.clis[i].clone();
            let place = self.places.get(&row.id).cloned();
            let rule = place.as_ref().map_or("", |p| p.rule);
            let runs = |p: &Sampled| tree.harnesses(p.pid, &names_of(p, row)).contains(&&*cli);
            // Several panes and none recorded: the one that runs the row's
            // harness, if only one does, or stopped if all hold only shells.
            if let Some(found) = place
                .as_ref()
                .filter(|_| runs_harness(&cli) && rule == "pane.ambiguous")
            {
                let running: Vec<&String> = sweep
                    .panes
                    .iter()
                    .filter(|(id, p)| {
                        p.sessions.contains(&found.session)
                            && !p.dead
                            && !claimed.contains(*id)
                            && runs(p)
                    })
                    .map(|(id, _)| id)
                    .collect();
                let mut next = found.clone();
                match running.as_slice() {
                    [one] => {
                        claimed.insert((*one).clone());
                        next.pane = (*one).clone();
                        next.rule = "";
                    }
                    [] if quiet(&found.session) => next.rule = "harness.exited",
                    _ => continue,
                }
                self.places.insert(row.id.clone(), next);
                continue;
            }
            if !runs_harness(&cli) || !matches!(rule, "" | "pane.dead") {
                continue;
            }
            let mut pane = self.pane_of(row).to_owned();
            let mut session = session_name(row).to_owned();
            let mut own = sweep.panes.get(&pane);
            if rule == "pane.dead" {
                pane.clear();
                own = None;
            } else if let Some(p) = own {
                let first = p.sessions.first().map_or("", String::as_str);
                session = place.as_ref().map_or(first, |p| &p.session).to_owned();
            }
            let own = own.filter(|p| !p.dead);
            if own.is_some_and(|p| !tree.harnesses(p.pid, &names_of(p, row)).is_empty()) {
                continue;
            }
            let other = sweep.panes.iter().find(|(id, p)| {
                p.sessions.contains(&session)
                    && !p.dead
                    && **id != pane
                    && !claimed.contains(*id)
                    && runs(p)
            });
            match other {
                Some((id, _)) if !row.followed => {
                    claimed.insert(id.clone());
                    let moved = Place {
                        pane: id.clone(),
                        rule: "",
                        session,
                        server: sweep.server.to_owned(),
                    };
                    self.places.insert(row.id.clone(), moved);
                }
                _ => {
                    if own.is_some() && quiet(&session) {
                        self.exited.insert(pane);
                    }
                }
            }
        }
    }

    /// The state and rule of a row, and its pane's facts where it has one.
    fn state(&self, row: &Row, cli: &str, sweep: &Sweep, at: i64) -> Judged {
        let name = session_name(row).as_bytes();
        let headless = self.headless.contains(name);
        let listening = self.listening.contains(name);
        let blind = sweep.processes.is_none();
        let is = |state: &str, rule: &str| Judged {
            state: state.to_owned(),
            rule: rule.to_owned(),
            ..Judged::default()
        };
        let ran_headless = || is("working", "runner.headless");
        if !sweep.available {
            return if headless {
                ran_headless()
            } else if row.pane.is_empty() && listening {
                is("no-runner", "runner.absent")
            } else if sweep.problem.is_empty() {
                is("unknown", "pane.unavailable")
            } else {
                is("unknown", sweep.problem)
            };
        }
        if let Some(found) = self.places.get(&row.id).filter(|p| !p.rule.is_empty()) {
            return match found.rule {
                "pane.missing" | "pane.dead" if blind => is("unknown", "processes.unavailable"),
                "pane.ambiguous" => is("unknown", "pane.ambiguous"),
                _ if headless => ran_headless(),
                rule => {
                    let (state, rule) = absent(rule, listening);
                    is(state, rule)
                }
            };
        }
        let pane = self.pane_of(row);
        let Some(p) = sweep.panes.get(pane) else {
            return is("gone", "pane.missing");
        };
        let exited = self.exited.contains(pane);
        let facts = |state: &str, rule: &str| Judged {
            pid: p.pid,
            activity: p.activity.min(at),
            ..is(state, rule)
        };
        if (p.dead || exited) && headless {
            facts("working", "runner.headless")
        } else if p.dead && blind {
            // A run outside the pane cannot be ruled out.
            facts("unknown", "processes.unavailable")
        } else if p.dead {
            facts("gone", "pane.dead")
        } else if exited && runs_harness(cli) {
            facts("gone", "harness.exited")
        } else {
            Judged {
                hash: p.hash.clone(),
                ..facts(&p.state, &p.rule)
            }
        }
    }

    /// Whether a row's tmux session is gone: the server it was recorded on
    /// answered and has none of that name, and nothing waits or runs for the seat
    /// outside it. A restarted server proves nothing about the row.
    fn closed(&self, row: &Row, sweep: &Sweep) -> bool {
        let name = session_name(row);
        sweep.available
            && sweep.processes.is_some()
            && !row.followed
            && !row.pane.is_empty()
            && !row.server.is_empty()
            && row.server == sweep.server
            && self.places.get(&row.id).map(|p| p.rule) == Some("pane.missing")
            && !self.listening.contains(name.as_bytes())
            && !self.headless.contains(name.as_bytes())
            && !sweep
                .panes
                .values()
                .any(|p| p.sessions.iter().any(|s| s == name))
    }
}

/// Every row by its ID, as one sweep at `at` shows it.
pub fn judge(rows: &[Entry], sweep: &Sweep, at: i64) -> BTreeMap<String, Judged> {
    let mut judgement = Judgement {
        clis: rows.iter().map(|e| e.cli.clone()).collect(),
        ..Judgement::default()
    };
    if sweep.available {
        let stored: Vec<Row> = rows.iter().map(|e| e.row.clone()).collect();
        let listed: BTreeMap<String, Listed> = sweep
            .panes
            .iter()
            .map(|(id, p)| {
                let listed = Listed {
                    sessions: p.sessions.clone(),
                    dead: p.dead,
                };
                (id.clone(), listed)
            })
            .collect();
        judgement.places = locate(&stored, sweep.server, &listed);
    }
    if let Some(table) = sweep.processes {
        judgement.judge(rows, sweep, table);
    }
    rows.iter()
        .zip(&judgement.clis)
        .map(|(e, cli)| {
            let judged = Judged {
                pane: judgement.pane_of(&e.row).to_owned(),
                cli: cli.clone(),
                closed: judgement.closed(&e.row, sweep),
                unplaced: judgement
                    .places
                    .get(&e.row.id)
                    .is_some_and(|p| !p.rule.is_empty()),
                ..judgement.state(&e.row, cli, sweep, at)
            };
            (e.row.id.clone(), judged)
        })
        .collect()
}

pub fn absent(place: &str, listening: bool) -> (&str, &str) {
    match place {
        "pane.missing" if listening => ("no-runner", "runner.absent"),
        "pane.ambiguous" => ("unknown", "pane.ambiguous"),
        _ => ("gone", place),
    }
}
