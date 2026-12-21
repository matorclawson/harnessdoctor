//! Where each hand-registered row's session is in one tmux sweep: a pane, or
//! why none. Port of `locate` in `panes.go`; the cases are
//! `contracts/v1/collector/places.json`.

use std::collections::{BTreeMap, BTreeSet};

use crate::find::{session_name, Placement, Sample, SampledPane, Target};
use crate::{listener_seat, take_census, Process, Tree};

/// Finds the pane of every hand-registered row, by session name. `server` is
/// the tmux server the sweep listed.
pub fn locate(
    targets: &[Target],
    server: &str,
    panes: &BTreeMap<String, SampledPane>,
) -> BTreeMap<String, Placement> {
    // A session name to its pane IDs, in order.
    let mut sessions: BTreeMap<&str, Vec<&str>> = BTreeMap::new();
    for (id, p) in panes {
        for s in &p.sessions {
            sessions.entry(s).or_default().push(id);
        }
    }
    sessions.values_mut().for_each(|ids| ids.sort());
    let ids_of = |name: &str| sessions.get(name).map(Vec::as_slice).unwrap_or_default();
    let is_in = |pane: &str, session: &str| {
        panes
            .get(pane)
            .is_some_and(|p| p.sessions.iter().any(|s| s == session))
    };
    let mut out = BTreeMap::new();
    let mut claimed: BTreeSet<&str> = BTreeSet::new();
    let mut moved: Vec<(&Target, String)> = Vec::new();
    for t in targets {
        if t.followed {
            claimed.insert(&t.pane);
            continue;
        }
        if t.pane.is_empty() {
            // Listed for its mail listener alone.
            out.insert(
                t.id.clone(),
                Placement {
                    rule: "pane.missing".into(),
                    ..Placement::default()
                },
            );
            continue;
        }
        let restarted = !t.server.is_empty() && t.server != server;
        let mut want = t.session.clone();
        if want.is_empty() {
            // A row written before sessions were recorded.
            let name = [&t.name, &t.id].into_iter().find(|n| !n.is_empty());
            let name = name.map_or("", |n| n.as_str());
            want =
                if is_in(&t.pane, name) || !ids_of(name).is_empty() || !panes.contains_key(&t.pane)
                {
                    name.to_string()
                } else {
                    panes[&t.pane].sessions[0].clone()
                };
        } else if ids_of(&want).is_empty()
            && !restarted
            && !t.server.is_empty()
            && panes.contains_key(&t.pane)
        {
            want = panes[&t.pane].sessions[0].clone(); // renamed, on the same tmux server
        }
        // A pane that has died is left for a live one of the same session, when
        // there is one: a seat restarted in a new window of its session.
        let gives_way = panes.get(&t.pane).is_some_and(|p| p.dead)
            && ids_of(&want).iter().any(|id| !panes[*id].dead);
        if !restarted && is_in(&t.pane, &want) && !claimed.contains(t.pane.as_str()) && !gives_way {
            claimed.insert(&t.pane);
            out.insert(
                t.id.clone(),
                Placement {
                    pane: t.pane.clone(),
                    session: want,
                    server: server.into(),
                    ..Placement::default()
                },
            );
            continue;
        }
        moved.push((t, want));
    }
    // Rows whose pane is gone take what their session has that no other row holds.
    for (t, want) in moved {
        let (mut free, mut dead) = (Vec::new(), false);
        for id in ids_of(&want) {
            if panes[*id].dead {
                dead = true;
            } else if !claimed.contains(id) {
                free.push(*id);
            }
        }
        let placed = match free.len() {
            1 => {
                claimed.insert(free[0]);
                Placement {
                    pane: free[0].into(),
                    session: want,
                    server: server.into(),
                    ..Placement::default()
                }
            }
            n if n > 1 => Placement {
                rule: "pane.ambiguous".into(),
                session: want,
                server: server.into(),
                ..Placement::default()
            },
            _ if dead => Placement {
                rule: "pane.dead".into(),
                ..Placement::default()
            },
            _ => Placement {
                rule: "pane.missing".into(),
                ..Placement::default()
            },
        };
        out.insert(t.id.clone(), placed);
    }
    out
}

/// Whether a row says a harness runs it.
fn runs_harness(t: &Target) -> bool {
    matches!(t.cli.as_str(), "Codex" | "Claude Code" | "agy")
}

/// The seat names a row's pane answers to.
fn names_of<'a>(p: &'a SampledPane, t: &'a Target) -> Vec<&'a [u8]> {
    [t.id.as_str(), session_name(t)]
        .into_iter()
        .chain(p.sessions.iter().map(String::as_str))
        .map(str::as_bytes)
        .collect()
}

impl Sample {
    /// Adds what the process table says about a sweep: which missing sessions
    /// still have a mail listener or a harness it started, and which harness
    /// rows have lost theirs. A row whose harness now runs in another pane of
    /// its session moves there. Without a table nothing of this is known.
    pub fn judge(&mut self, targets: &[Target], table: Option<&[Process]>) {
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
        for t in targets {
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
        // A row follows what runs: its seat may have been restarted in another harness.
        let mut targets = targets.to_vec();
        self.running.clear();
        for t in &mut targets {
            if let Some(cli) = self.running_for(&tree, t) {
                self.running.insert(t.id.clone(), cli.to_string());
                t.cli = cli.to_string();
            }
        }
        for t in &targets {
            let placed = self.places.get(&t.id).cloned();
            let place = placed.clone().unwrap_or_default();
            if runs_harness(t) && place.rule == "pane.ambiguous" {
                self.settle(&tree, t, &place, &mut claimed);
                continue;
            }
            if !runs_harness(t)
                || placed.is_some() && !place.rule.is_empty() && place.rule != "pane.dead"
            {
                continue;
            }
            let mut pane = self.pane(t).to_string();
            let mut session = session_name(t).to_string();
            let mut own = self.panes.get(&pane).cloned();
            if place.rule == "pane.dead" {
                pane.clear();
                own = None;
            } else if let Some(o) = &own {
                session = o.sessions[0].clone();
                if placed.is_some() {
                    session = place.session.clone();
                }
            }
            if own
                .as_ref()
                .is_some_and(|o| !o.dead && tree.harness(o.pid, &names_of(o, t)).is_some())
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
                    other = id.clone();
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

    /// The harness that runs in a harness row's own pane. Another pane of the
    /// session is not taken for the row on the strength of another harness.
    fn running_for(&self, tree: &Tree, t: &Target) -> Option<&'static str> {
        let rule = self.places.get(&t.id).map_or("", |p| p.rule.as_str());
        if !runs_harness(t) || !rule.is_empty() {
            return None;
        }
        let p = self.panes.get(self.pane(t)).filter(|p| !p.dead)?;
        tree.harness(p.pid, &names_of(p, t))
    }

    /// Decides a session with several panes and none recorded: the one that
    /// runs the row's harness, if only one does, or stopped if all hold only
    /// shells.
    fn settle(
        &mut self,
        tree: &Tree,
        t: &Target,
        place: &Placement,
        claimed: &mut BTreeSet<String>,
    ) {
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
                    rule: "harness.exited".into(),
                    session: place.session.clone(),
                    server: place.server.clone(),
                    ..Placement::default()
                },
            );
        }
    }

    /// Whether a session's live panes all hold only shells.
    fn quiet_session(&self, tree: &Tree, session: &str) -> bool {
        self.panes
            .values()
            .filter(|p| !p.dead && p.sessions.iter().any(|s| s == session))
            .all(|p| tree.only_shells(p.pid))
    }
}

/// `strconv.Atoi` without its error: text that is no number is zero, and one
/// out of range is the nearest number there is.
fn atoi(s: &str) -> i64 {
    let digits = s.strip_prefix(['+', '-']).unwrap_or(s);
    if digits.is_empty() || !digits.bytes().all(|b| b.is_ascii_digit()) {
        return 0;
    }
    s.parse().unwrap_or(if s.starts_with('-') {
        i64::MIN
    } else {
        i64::MAX
    })
}

/// Reads one `list-panes -a` in the sweep format, and the tmux server it came
/// from. A grouped session lists a pane once for each of its sessions. The path
/// keeps the bytes tmux gave; session names and the server are text, which tmux
/// guarantees of a session name (it refuses any other).
pub fn parse_sweep(listing: &[u8]) -> (String, BTreeMap<String, SampledPane>) {
    let (mut server, mut panes): (String, BTreeMap<String, SampledPane>) =
        (String::new(), BTreeMap::new());
    let text = |b: &[u8]| String::from_utf8_lossy(b).into_owned();
    for line in listing.split(|&b| b == b'\n') {
        let f: Vec<&[u8]> = line.splitn(8, |&b| b == b'\t').collect();
        let exact = f.first().is_some_and(|id| {
            id.strip_prefix(b"%")
                .is_some_and(|n| !n.is_empty() && n.iter().all(u8::is_ascii_digit))
        });
        if f.len() != 8 || !exact {
            continue;
        }
        server = text(f[5]);
        let id = text(f[0]);
        if let Some(p) = panes.get_mut(&id) {
            p.sessions.push(text(f[6]));
            continue;
        }
        panes.insert(
            id,
            SampledPane {
                pid: atoi(&text(f[2])),
                dead: f[1] == b"1",
                sessions: vec![text(f[6])],
                path: f[7].to_vec(),
                // A window's activity time speaks for a pane only when it is alone there.
                activity: if f[4] == b"1" { atoi(&text(f[3])) } else { 0 },
            },
        );
    }
    (server, panes)
}

impl Sample {
    /// Whether a row's tmux session is gone: the server it was recorded on
    /// answered and has no session of that name, and nothing waits or runs for
    /// the seat outside it. A restarted server proves nothing about the row.
    pub fn closed(&self, t: &Target) -> bool {
        let name = session_name(t);
        let rule = self.places.get(&t.id).map_or("", |p| p.rule.as_str());
        if !self.available
            || self.blind
            || t.followed
            || t.pane.is_empty()
            || t.server.is_empty()
            || t.server != self.server
            || rule != "pane.missing"
            || self.listening.contains(name)
            || self.headless.contains(name)
        {
            return false;
        }
        !self
            .panes
            .values()
            .any(|p| p.sessions.iter().any(|s| s == name))
    }

    /// Whether the process table has anything to say about a sweep.
    pub fn needs_processes(&self, targets: &[Target]) -> bool {
        targets.iter().any(|t| {
            let rule = self.places.get(&t.id).map_or("", |p| p.rule.as_str());
            matches!(rule, "pane.missing" | "pane.dead" | "pane.ambiguous")
                || t.pane.is_empty()
                || runs_harness(t) && self.panes.contains_key(self.pane(t))
        })
    }
}

/// Which rows of the inventory a sweep's places move, and where. `current` is
/// the inventory as it is now, `swept` as the sweep read it: a row edited since
/// is left alone. A row moves whole, and two rows of a host never end in one
/// pane, judged by where every row would end up, so that rows can exchange
/// panes; a refused row stays where it is, which can refuse another in turn.
/// The result is by position in `current`. Writing the inventory is not done here.
pub fn plan_moves(
    current: &[Target],
    swept: &[Target],
    places: &BTreeMap<String, Placement>,
) -> BTreeMap<usize, Placement> {
    let changed: BTreeMap<&str, &Target> = swept
        .iter()
        .filter(|t| {
            places.get(&t.id).is_some_and(|p| {
                p.rule.is_empty()
                    && (t.session != p.session || t.server != p.server || t.pane != p.pane)
            })
        })
        .map(|t| (t.id.as_str(), t))
        .collect();
    let mut moving: BTreeMap<usize, Placement> = BTreeMap::new();
    for (i, t) in current.iter().enumerate() {
        // The name is withheld from the sweep when following is off.
        if let Some(was) = changed.get(t.id.as_str()) {
            let mut now = t.clone();
            now.name = was.name.clone();
            if now == **was {
                moving.insert(i, places[&t.id].clone());
            }
        }
    }
    loop {
        let mut ends: BTreeMap<(&str, &str), u32> = BTreeMap::new();
        for (i, t) in current.iter().enumerate() {
            let pane = moving.get(&i).map_or(&t.pane, |p| &p.pane);
            *ends.entry((&t.host, pane)).or_default() += 1;
        }
        let refused: Vec<usize> = moving
            .iter()
            .filter(|(i, p)| {
                let t = &current[**i];
                p.pane != t.pane && ends[&(t.host.as_str(), p.pane.as_str())] > 1
            })
            .map(|(i, _)| *i)
            .collect();
        if refused.is_empty() {
            return moving;
        }
        for i in refused {
            moving.remove(&i);
        }
    }
}
