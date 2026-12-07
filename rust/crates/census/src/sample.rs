//! What the process table adds to a sweep of tmux, and what a sweep says of a
//! row: the port of `judge`, `settle`, `quietSession` and the sampled half of
//! `paneFacts` in `panes.go` and `collect.go`, with the process-tree walks of
//! `census.go`. The cases are `contracts/v1/collector/liveness.json`.

use std::collections::{BTreeMap, BTreeSet, VecDeque};

use crate::places::{Placement, Row, SampledPane};
use crate::{cli, listener_seat, take_census, Pane, Process, Tree};

/// One sweep of tmux, as far as it has been read.
#[derive(Clone, Debug, Default)]
pub struct Sample {
    /// Seats with a mail listener.
    pub listening: BTreeSet<String>,
    /// Panes of harness rows that hold only shells.
    pub exited: BTreeSet<String>,
    /// Seats whose mail listener has a harness running.
    pub headless: BTreeSet<String>,
    /// The process table was needed and could not be read.
    pub blind: bool,
    /// Which tmux server was listed.
    pub server: String,
    pub available: bool,
    /// Why not, as a rule.
    pub problem: String,
    pub panes: BTreeMap<String, SampledPane>,
    pub places: BTreeMap<String, Placement>,
}

impl<'a> Tree<'a> {
    /// The harness processes from a pane's first process down, nearest first. What
    /// lies below another seat's mail listener is that seat's run, not the pane's,
    /// unless it belongs to another account.
    fn harnesses(&self, pid: i64, own: &[Vec<u8>]) -> Vec<&'a Process> {
        let mut found = Vec::new();
        let mut seen = BTreeSet::new();
        let mut queue = VecDeque::from([(pid, false)]);
        while let Some((at, taken)) = queue.pop_front() {
            let Some(&p) = self.by_pid.get(&at) else {
                continue;
            };
            if !seen.insert(at) {
                continue;
            }
            let taken = taken || listener_seat(p).is_some_and(|s| !own.iter().any(|o| o == s));
            if cli(p).is_some() && (!taken || p.foreign) {
                found.push(p);
            }
            for child in self.children.get(&at).into_iter().flatten() {
                queue.push_back((child.pid, taken));
            }
        }
        found
    }

    fn harness(&self, pid: i64, own: &[Vec<u8>]) -> bool {
        !self.harnesses(pid, own).is_empty()
    }

    /// Whether that kind of harness runs from a pane's first process down.
    fn runs(&self, pid: i64, kind: &str, own: &[Vec<u8>]) -> bool {
        self.harnesses(pid, own)
            .iter()
            .any(|p| cli(p) == Some(kind))
    }
}

/// Whether a row says a harness runs it.
fn runs_harness(t: &Row) -> bool {
    t.cli == "Codex" || t.cli == "Claude Code"
}

pub fn session_name(t: &Row) -> &str {
    if !t.session.is_empty() {
        &t.session
    } else if !t.name.is_empty() {
        &t.name
    } else {
        &t.id
    }
}

/// The seat names a row's pane answers to.
fn names_of(p: &SampledPane, t: &Row) -> Vec<Vec<u8>> {
    let mut names = vec![
        t.id.clone().into_bytes(),
        session_name(t).as_bytes().to_vec(),
    ];
    names.extend(p.sessions.iter().map(|s| s.clone().into_bytes()));
    names
}

/// What a row is when no pane was found for it. A session that is gone while its
/// seat's mail listener still waits has no runner here, which is not the same as
/// a process that stopped.
fn absent(rule: &str, listening: bool) -> (&'static str, String) {
    match rule {
        "pane.ambiguous" => ("unknown", rule.to_string()),
        "pane.missing" if listening => ("no-runner", "runner.absent".to_string()),
        _ => ("gone", rule.to_string()),
    }
}

impl Sample {
    /// Where a row's session was found, or where it was recorded.
    pub fn pane(&self, t: &Row) -> String {
        self.places
            .get(&t.id)
            .map_or_else(|| t.pane.clone(), |p| p.pane.clone())
    }

    fn census_panes(&self) -> Vec<Pane> {
        self.panes
            .iter()
            .map(|(id, p)| Pane {
                session: p.sessions[0].clone().into_bytes(),
                pane: id.clone().into_bytes(),
                pid: p.pid,
                dead: p.dead,
                socket: Vec::new(),
            })
            .collect()
    }

    /// Whether a session's live panes all hold only shells.
    fn quiet_session(&self, tree: &Tree, session: &str) -> bool {
        self.panes
            .values()
            .filter(|p| !p.dead && p.sessions.iter().any(|s| s == session))
            .all(|p| tree.only_shells(p.pid))
    }

    /// Adds what the process table says about a sweep: which missing sessions still
    /// have a mail listener or a harness it started, and which harness rows have
    /// lost theirs. A row whose harness now runs in another pane of its session
    /// moves there. Without a table nothing of this is known.
    pub fn judge(&mut self, rows: &[Row], table: Option<&[Process]>) {
        self.listening.clear();
        self.exited.clear();
        self.headless.clear();
        let Some(table) = table else {
            self.blind = true;
            return;
        };
        for h in take_census(table, &self.census_panes()).headless {
            // A run outside every pane that a mail listener started is that seat's.
            if !h.seat.is_empty() {
                self.headless
                    .insert(String::from_utf8_lossy(&h.seat).into_owned());
            }
        }
        for p in table {
            if let Some(seat) = listener_seat(p) {
                self.listening
                    .insert(String::from_utf8_lossy(seat).into_owned());
            }
        }
        let tree = Tree::of(table);
        let mut claimed: BTreeSet<String> = BTreeSet::new();
        for t in rows {
            match self.places.get(&t.id) {
                Some(p) if !p.pane.is_empty() => {
                    claimed.insert(p.pane.clone());
                }
                _ if t.followed => {
                    claimed.insert(t.pane.clone());
                }
                _ => {}
            }
        }
        for t in rows {
            let placed = self.places.contains_key(&t.id);
            let place = self.places.get(&t.id).cloned().unwrap_or_default();
            if runs_harness(t) && place.rule == "pane.ambiguous" {
                self.settle(&tree, t, &place, &mut claimed);
                continue;
            }
            if !runs_harness(t) || placed && !place.rule.is_empty() && place.rule != "pane.dead" {
                continue;
            }
            let (mut pane, mut session) = (self.pane(t), session_name(t).to_string());
            let mut own = self.panes.get(&pane).cloned();
            if place.rule == "pane.dead" {
                pane.clear();
                own = None;
            } else if let Some(o) = &own {
                session = if placed {
                    place.session.clone()
                } else {
                    o.sessions[0].clone()
                };
            }
            if own
                .as_ref()
                .is_some_and(|o| !o.dead && tree.harness(o.pid, &names_of(o, t)))
            {
                continue;
            }
            let mut other = String::new();
            for (id, p) in &self.panes {
                if !p.sessions.contains(&session) || p.dead {
                    continue;
                }
                if *id != pane
                    && !claimed.contains(id)
                    && other.is_empty()
                    && tree.runs(p.pid, &t.cli, &names_of(p, t))
                {
                    other.clone_from(id);
                }
            }
            if !other.is_empty() && !t.followed {
                claimed.insert(other.clone());
                self.places.insert(
                    t.id.clone(),
                    Placement {
                        pane: other,
                        session,
                        server: self.server.clone(),
                        ..Placement::default()
                    },
                );
            } else if own.is_some_and(|o| !o.dead) && self.quiet_session(&tree, &session) {
                self.exited.insert(pane);
            }
        }
    }

    /// Decides a session with several panes and none recorded: the one that runs
    /// the row's harness, if only one does, or stopped if all hold only shells.
    fn settle(&mut self, tree: &Tree, t: &Row, place: &Placement, claimed: &mut BTreeSet<String>) {
        let running: Vec<String> = self
            .panes
            .iter()
            .filter(|(id, p)| {
                p.sessions.contains(&place.session)
                    && !p.dead
                    && !claimed.contains(*id)
                    && tree.runs(p.pid, &t.cli, &names_of(p, t))
            })
            .map(|(id, _)| id.clone())
            .collect();
        if running.len() == 1 {
            claimed.insert(running[0].clone());
            self.places.insert(
                t.id.clone(),
                Placement {
                    pane: running[0].clone(),
                    session: place.session.clone(),
                    server: place.server.clone(),
                    ..Placement::default()
                },
            );
        } else if running.is_empty() && self.quiet_session(tree, &place.session) {
            self.places.insert(
                t.id.clone(),
                Placement {
                    rule: "harness.exited".to_string(),
                    session: place.session.clone(),
                    server: place.server.clone(),
                    ..Placement::default()
                },
            );
        }
    }

    /// The state and rule of a row after a sweep: the sampled half of `paneFacts`.
    pub fn facts(&self, t: &Row) -> (String, String) {
        let session = session_name(t);
        let (mut state, mut rule) = ("unknown".to_string(), "pane.unavailable".to_string());
        if !self.available {
            if !self.problem.is_empty() {
                rule.clone_from(&self.problem);
            }
            if self.headless.contains(session) {
                return ("working".to_string(), "runner.headless".to_string());
            }
            if t.pane.is_empty() && self.listening.contains(session) {
                return ("no-runner".to_string(), "runner.absent".to_string());
            }
            return (state, rule);
        }
        if let Some(found) = self.places.get(&t.id).filter(|f| !f.rule.is_empty()) {
            if self.blind && (found.rule == "pane.missing" || found.rule == "pane.dead") {
                return (state, "processes.unavailable".to_string());
            }
            let (s, r) = absent(&found.rule, self.listening.contains(session));
            (state, rule) = (s.to_string(), r);
            if found.rule != "pane.ambiguous" && self.headless.contains(session) {
                return ("working".to_string(), "runner.headless".to_string());
            }
            return (state, rule);
        }
        let at = self.pane(t);
        let Some(p) = self.panes.get(&at) else {
            return ("gone".to_string(), "pane.missing".to_string());
        };
        if (p.dead || self.exited.contains(&at)) && self.headless.contains(session) {
            return ("working".to_string(), "runner.headless".to_string());
        }
        if p.dead {
            if self.blind {
                // A run outside the pane cannot be ruled out.
                return ("unknown".to_string(), "processes.unavailable".to_string());
            }
            return ("gone".to_string(), "pane.dead".to_string());
        }
        if self.exited.contains(&at) && runs_harness(t) {
            return ("gone".to_string(), "harness.exited".to_string());
        }
        (p.state.clone(), p.rule.clone())
    }
}
