//! The rows an inventory lacks, when its owner has switched discovery on: the
//! port of `unregistered` and `lookAround` in `discover.go`. The cases are
//! `contracts/v1/collector/discovery.json` and `discovery-run.json`.
//!
//! Recording the rows, and giving up the pane numbers of rows that are stale,
//! is the collector's and is not ported.

use std::collections::{BTreeMap, BTreeSet};
use std::time::Instant;

use crate::capture::{self, Tmux};
use crate::follow::Entry;
use crate::liveness::Sampled;
use crate::places::{locate, Listed, Row};
use crate::{listener_seat, Process, Tree};

/// One look for what `rows` lack: tmux listed and the process table read. Only
/// the caller knows whether the inventory asks for it: discovery on and
/// following off. Nothing is learned, and the reason given for this machine's
/// log, where tmux cannot be listed for a reason other than that there is none,
/// or where `processes` gives nothing. A `host` that cannot be one is "host".
pub fn look(
    rows: &[Entry],
    tmux: &Tmux,
    processes: impl FnOnce() -> Option<Vec<Process>>,
    host: &str,
    until: Instant,
) -> Result<Found, String> {
    let (server, panes) = match capture::list(tmux, until) {
        Ok(listed) => listed,
        Err(refused) if refused.no_server => Default::default(),
        Err(refused) => return Err(refused.detail),
    };
    let panes = panes.into_iter().map(|(id, p)| (id, p.pane)).collect();
    let table = processes().ok_or("the process table could not be read")?;
    let host = if crate::valid_id(host.as_bytes()) {
        host
    } else {
        "host"
    };
    Ok(unregistered(rows, &server, &panes, &table, host))
}

#[derive(Debug, Default)]
pub struct Found {
    /// Rows to record, for sessions with a harness.
    pub keep: Vec<Entry>,
    /// Rows that last only as long as a listener does.
    pub passing: Vec<Entry>,
    /// Rows whose recorded pane number a kept row now has.
    pub stale: Vec<Entry>,
}

fn session_name(row: &Row) -> &str {
    [&row.session, &row.name]
        .into_iter()
        .find(|s| !s.is_empty())
        .unwrap_or(&row.id)
}

/// What `rows` lack of the panes of the tmux `server` and the process table. A
/// new row takes the host of the last row, and `host` where there is none.
pub fn unregistered(
    rows: &[Entry],
    server: &str,
    panes: &BTreeMap<String, Sampled>,
    processes: &[Process],
    host: &str,
) -> Found {
    let mut named: BTreeSet<&str> = BTreeSet::new();
    let mut taken: BTreeSet<&str> = BTreeSet::new();
    let mut host = host;
    for e in rows {
        named.extend([e.row.id.as_str(), session_name(&e.row)]);
        host = &e.host;
        if e.row.followed {
            taken.insert(&e.row.pane);
        }
    }
    // Only a pane a row is in now is spoken for. A recorded number whose pane is
    // gone can come round again after tmux restarts.
    let stored: Vec<Row> = rows.iter().map(|e| e.row.clone()).collect();
    let listed: BTreeMap<String, Listed> = panes
        .iter()
        .map(|(id, p)| {
            let listed = Listed {
                sessions: p.sessions.clone(),
                dead: p.dead,
            };
            (id.clone(), listed)
        })
        .collect();
    for place in locate(&stored, server, &listed).values() {
        if let Some((id, pane)) = panes.get_key_value(&place.pane) {
            taken.insert(id);
            // A renamed or grouped session.
            named.extend(pane.sessions.iter().map(String::as_str));
        }
    }
    let tree = Tree::of(processes);
    // Sessions where more than shells and listeners run.
    let mut busy: BTreeSet<&str> = BTreeSet::new();
    let mut found = Found::default();
    let new = |id: &str, cli: &str, host: &str| Entry {
        row: Row {
            id: id.to_owned(),
            session: id.to_owned(),
            ..Row::default()
        },
        cli: cli.to_owned(),
        host: host.to_owned(),
    };
    for (id, p) in panes {
        for session in &p.sessions {
            let listens = tree
                .by_pid
                .get(&p.pid)
                .and_then(|first| listener_seat(first))
                .is_some_and(|seat| seat == session.as_bytes());
            if !p.dead && !tree.only_shells(p.pid) && !listens {
                busy.insert(session);
            }
            if p.dead
                || named.contains(session.as_str())
                || taken.contains(id.as_str())
                || !crate::valid_id(session.as_bytes())
            {
                continue;
            }
            let own: Vec<&str> = p.sessions.iter().map(String::as_str).collect();
            let Some(&cli) = tree.harnesses(p.pid, &own).first() else {
                continue;
            };
            let mut row = new(session, cli, host);
            row.row.pane.clone_from(id);
            server.clone_into(&mut row.row.server);
            found.keep.push(row);
            let held = rows.iter().filter(|e| e.row.pane == *id && e.host == host);
            found.stale.extend(held.cloned());
            named.extend(own);
            taken.insert(id);
        }
    }
    let mut seats: BTreeSet<&str> = BTreeSet::new();
    for p in processes {
        // A seat that is not UTF-8 is no valid ID, and Go lists it all the same.
        let Some(seat) = listener_seat(p).and_then(|s| std::str::from_utf8(s).ok()) else {
            continue;
        };
        if !seat.is_empty() && !named.contains(seat) && !busy.contains(seat) {
            seats.insert(seat);
        }
    }
    found.passing = seats.iter().map(|seat| new(seat, "none", host)).collect();
    found
}
