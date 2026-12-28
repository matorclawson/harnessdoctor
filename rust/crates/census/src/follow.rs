//! Keeping an inventory in step with its tmux server: the port of `parsePanes`
//! and `followInventory` in `follow.go`. The cases are
//! `contracts/v1/collector/follow.json`.
//!
//! A row belongs to a pane, so its ID, and with it its history, outlives a
//! rename. A row registered by hand is never removed while the same server runs.
//!
//! One difference from Go: a row is not added under the ID of a parked one. Go
//! adds it, and at the next sweep drops the parked row as registered again.
//!
//! Reading and writing the file are the collector's and are not ported.

use std::collections::{BTreeMap, BTreeSet};

use crate::places::Row;

/// A running pane, once for each session that holds its window.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Live {
    pub id: String,
    pub command: String,
    pub session: String,
    /// The pane its session currently shows.
    pub active: bool,
}

/// A row with what runs it and where.
#[derive(Clone, Debug, Default)]
pub struct Entry {
    pub row: Row,
    pub cli: String,
    pub host: String,
}

#[derive(Clone, Debug, Default)]
pub struct Inventory {
    pub follow: bool,
    /// The tmux server the panes belong to.
    pub server: String,
    /// The registered rows, in order.
    pub rows: Vec<Entry>,
    /// Hand-registered rows whose sessions are not back since a tmux restart.
    pub parked: Vec<Entry>,
}

/// The new inventory would not load: a row Go's reader rejects, or one pane or ID
/// named twice.
#[derive(Debug, PartialEq, Eq)]
pub struct Refused;

/// The server's identity and its running panes, from a listing of server, pane,
/// window and pane active, dead, command and session, tab separated. A dead pane
/// that tmux keeps has exited.
pub fn parse_panes(listing: &str) -> (String, Vec<Live>) {
    let (mut server, mut panes) = (String::new(), Vec::new());
    for line in listing.split('\n') {
        let f: Vec<&str> = line.splitn(6, '\t').collect();
        let &[from, id, active, dead, command, session] = f.as_slice() else {
            continue;
        };
        if !is_pane(id) {
            continue;
        }
        from.clone_into(&mut server);
        if dead != "1" {
            panes.push(Live {
                id: id.to_owned(),
                command: command.to_owned(),
                session: session.to_owned(),
                active: active == "11",
            });
        }
    }
    (server, panes)
}

/// What runs in a pane, by its command. Claude Code names its process after its
/// version.
fn harness(command: &str) -> &'static str {
    if crate::is_version(command.as_bytes()) {
        return "Claude Code";
    }
    let command = command.to_lowercase();
    if command.starts_with("codex") {
        "Codex"
    } else if command.starts_with("claude") {
        "Claude Code"
    } else if command == "agy" {
        "agy"
    } else {
        "none"
    }
}

/// The tmux session a hand-registered row belongs to: the one it was last found
/// in, else the name it shows.
fn session_name(row: &Row) -> &str {
    [&row.session, &row.name]
        .into_iter()
        .find(|s| !s.is_empty())
        .unwrap_or(&row.id)
}

/// The tmux name to show when it differs from the row's ID. A name that cannot
/// be sent leaves the ID showing.
fn display_name(id: &str, session: &str) -> String {
    if session == id || !crate::valid_id(session.as_bytes()) {
        String::new()
    } else {
        session.to_owned()
    }
}

/// Moves a row to a pane, and its recorded session and server with it.
fn place(row: &mut Row, pane: &str, session: &str, server: &str) {
    if !row.followed && !row.session.is_empty() {
        session.clone_into(&mut row.session);
        server.clone_into(&mut row.server);
    }
    pane.clone_into(&mut row.pane);
    row.name = display_name(&row.id, session);
}

pub(crate) fn is_pane(id: &str) -> bool {
    id.strip_prefix('%')
        .is_some_and(|n| !n.is_empty() && n.bytes().all(|b| b.is_ascii_digit()))
}

/// Whether the reader of the inventory would take these rows, as `parseInventory`
/// in `onboarding.go` judges them. A parked row is not judged until it returns.
fn loads(entries: &[Entry]) -> bool {
    let valid = |s: &str| crate::valid_id(s.as_bytes());
    let mut ids = BTreeSet::new();
    let mut panes = BTreeSet::new();
    entries.iter().all(|e| {
        let row = &e.row;
        is_pane(&row.pane)
            && (row.name.is_empty() || valid(&row.name))
            && valid(&row.id)
            && valid(&e.host)
            && (e.cli == "Claude Code" || valid(&e.cli))
            && ids.insert(&row.id)
            && panes.insert((&e.host, &row.pane))
    })
}

fn same(a: &[Entry], b: &[Entry]) -> bool {
    let all = |e: &Entry| {
        let r = &e.row;
        [
            &r.id, &r.name, &r.pane, &r.session, &r.server, &e.cli, &e.host,
        ]
        .map(String::clone)
    };
    a.iter().map(all).eq(b.iter().map(all))
}

/// The ID of a row that following adds for a pane: `followedID` in `follow.go`.
/// It differs by machine and by tmux server, so that one pane number met again
/// is a new row.
pub fn followed_id(device: &str, server: &str, pane: &str) -> String {
    let number = pane.strip_prefix('%').unwrap_or(pane);
    let mut hex = crate::sha256::hex(format!("{device}\n{server}\n{pane}").as_bytes());
    hex.truncate(20);
    format!("pane-{number}-{hex}")
}

/// The inventory after a listing of the panes of `server`, or nothing where it
/// is unchanged. `host` is the machine's name for rows added to an empty list,
/// and `new_id` gives the ID of a row added for a pane of a server.
///
/// With following off, `server` and `panes` are not used: the rows it added go,
/// and the rest lose the names that would no longer be kept up to date.
pub fn follow(
    inventory: &Inventory,
    server: &str,
    panes: &[Live],
    host: &str,
    new_id: impl Fn(&str, &str) -> String,
) -> Result<Option<Inventory>, Refused> {
    let followed = inventory.rows.iter().any(|e| e.row.followed);
    if !(inventory.follow || followed || !inventory.server.is_empty()) {
        return Ok(None);
    }
    let checked = |next: Inventory| {
        if loads(&next.rows) {
            Ok(Some(next))
        } else {
            Err(Refused)
        }
    };
    if !inventory.follow {
        let mut next = inventory.clone();
        next.server.clear();
        next.rows.retain(|e| !e.row.followed);
        next.rows.iter_mut().for_each(|e| e.row.name.clear());
        return checked(next);
    }
    // Without a listing every row would look exited.
    if server.is_empty() {
        return Ok(None);
    }
    // Grouped sessions list a pane once each.
    let mut by_pane: BTreeMap<&str, Vec<&Live>> = BTreeMap::new();
    let mut shown: BTreeMap<&str, &Live> = BTreeMap::new();
    for p in panes {
        by_pane.entry(&p.id).or_default().push(p);
        if p.active {
            shown.insert(&p.session, p);
        }
    }
    let in_pane = |id: &str| by_pane.get(id).map_or(&[][..], Vec::as_slice);
    let restarted = !inventory.server.is_empty() && inventory.server != server;
    let host = inventory.rows.last().map_or(host, |e| &e.host);
    // A parked row keeps its ID for when its session is back.
    let used: BTreeSet<&str> = inventory
        .rows
        .iter()
        .chain(&inventory.parked)
        .map(|e| e.row.id.as_str())
        .collect();
    let mut covered: BTreeSet<String> = BTreeSet::new();
    let mut taken: BTreeSet<String> = BTreeSet::new();
    let mut rows: Vec<Entry> = Vec::new();
    let mut waiting = inventory.parked.clone();
    for entry in &inventory.rows {
        let t = &entry.row;
        let mut pane = t.pane.as_str();
        if restarted {
            if t.followed {
                continue; // its pane is gone, and its ID goes with it
            }
            // Only the session name can carry a row to a new server.
            pane = shown.get(session_name(t)).map_or("", |p| &p.id);
        }
        let mut found = in_pane(pane);
        if found.is_empty() && !restarted && !t.followed {
            // The pane was recreated: the row stays with its session.
            if let Some(p) = shown.get(session_name(t)) {
                let named = inventory.rows.iter().any(|e| e.row.pane == p.id);
                if !taken.contains(&p.id) && !named {
                    pane = &p.id;
                    found = in_pane(pane);
                }
            }
        }
        if found.is_empty() || restarted && taken.contains(pane) {
            // Its pane has exited, or its session is not back yet. A row
            // registered by hand stays; after a restart, aside.
            if restarted {
                waiting.push(entry.clone());
            } else if !t.followed {
                rows.push(entry.clone());
            }
            continue;
        }
        let mut p = found[0];
        for &f in found {
            covered.insert(f.session.clone());
            if f.session == t.name || f.session == t.id {
                p = f;
            }
        }
        for &f in found {
            if f.session == t.session {
                p = f;
            }
        }
        taken.insert(pane.to_owned());
        let mut next = entry.clone();
        place(&mut next.row, pane, &p.session, server);
        let cli = harness(&p.command);
        if entry.cli == "none" && cli != "none" {
            cli.clone_into(&mut next.cli);
        }
        rows.push(next);
    }
    // A waiting row returns before its session could be added as a new one.
    let mut still = Vec::new();
    let mut here: BTreeSet<String> = rows.iter().map(|e| e.row.id.clone()).collect();
    // An ID that waits twice keeps its later row.
    let latest: BTreeMap<&str, usize> = waiting
        .iter()
        .enumerate()
        .map(|(i, e)| (e.row.id.as_str(), i))
        .collect();
    for (i, entry) in waiting.iter().enumerate() {
        let t = &entry.row;
        if here.contains(&t.id) || latest[t.id.as_str()] != i {
            continue; // registered again meanwhile
        }
        let name = session_name(t);
        let Some(p) = shown.get(name) else {
            still.push(entry.clone());
            continue;
        };
        // The waiting row comes first: a row that following added while the
        // session had another name makes way. A hand-registered one does not.
        let holds = |e: &Entry| {
            e.row.pane == p.id || in_pane(&e.row.pane).iter().any(|l| l.session == name)
        };
        if rows.iter().any(|e| holds(e) && !e.row.followed) {
            still.push(entry.clone());
            continue;
        }
        rows.retain(|e| !holds(e));
        here.insert(t.id.clone());
        covered.insert(name.to_owned());
        taken.insert(p.id.clone());
        let mut next = entry.clone();
        place(&mut next.row, &p.id, name, server);
        rows.push(next);
    }
    // A session with no row is added by the pane it shows.
    for p in panes {
        if !p.active || covered.contains(&p.session) || taken.contains(&p.id) {
            continue;
        }
        let id = new_id(server, &p.id);
        if used.contains(id.as_str()) {
            continue;
        }
        covered.insert(p.session.clone());
        taken.insert(p.id.clone());
        rows.push(Entry {
            row: Row {
                name: display_name(&id, &p.session),
                id,
                pane: p.id.clone(),
                followed: true,
                ..Row::default()
            },
            cli: harness(&p.command).to_owned(),
            host: host.to_owned(),
        });
    }
    if inventory.server == server && same(&rows, &inventory.rows) && same(&still, &inventory.parked)
    {
        return Ok(None);
    }
    checked(Inventory {
        follow: true,
        server: server.to_owned(),
        rows,
        parked: still,
    })
}
