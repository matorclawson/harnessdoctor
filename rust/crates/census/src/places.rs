//! Which pane each inventory row is in: the port of `locate` in `panes.go`. The
//! cases are `contracts/v1/collector/places.json`.
//!
//! One difference from Go: a followed row holds its pane wherever it stands in
//! the inventory. Go gives that pane to an ordinary row listed before it.

use std::collections::{BTreeMap, HashSet};

/// A row as the inventory stores it. An empty field is one that is not set.
#[derive(Clone, Debug, Default)]
pub struct Row {
    pub id: String,
    pub name: String,
    pub pane: String,
    pub session: String,
    /// The tmux server `pane` belongs to.
    pub server: String,
    /// It moves with the pane its session shows, which is found elsewhere.
    pub followed: bool,
}

/// A pane of the listing, by the sessions that hold its window, in the order
/// tmux gave them.
#[derive(Clone, Debug, Default)]
pub struct Listed {
    pub sessions: Vec<String>,
    pub dead: bool,
}

/// A row with no `rule` was found.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Place {
    pub pane: String,
    pub rule: &'static str,
    pub session: String,
    pub server: String,
}

fn none(rule: &'static str) -> Place {
    Place {
        rule,
        ..Place::default()
    }
}

/// The place of every row that is not followed.
pub fn locate(
    rows: &[Row],
    server: &str,
    panes: &BTreeMap<String, Listed>,
) -> BTreeMap<String, Place> {
    // Session name to its pane IDs, in order.
    let mut sessions: BTreeMap<&str, Vec<&str>> = BTreeMap::new();
    for (id, pane) in panes {
        for session in &pane.sessions {
            sessions.entry(session).or_default().push(id);
        }
    }
    let of = |name: &str| sessions.get(name).map_or(&[][..], Vec::as_slice);
    let first = |pane: &str| panes.get(pane).and_then(|p| p.sessions.first());
    let mut out = BTreeMap::new();
    // Before any other row, so that the order of the inventory says nothing.
    let mut claimed: HashSet<&str> = rows
        .iter()
        .filter(|row| row.followed)
        .map(|row| row.pane.as_str())
        .collect();
    let mut moved: Vec<(&Row, &str)> = Vec::new();
    for row in rows {
        if row.followed {
            continue;
        }
        if row.pane.is_empty() {
            // Listed for its mail listener alone.
            out.insert(row.id.clone(), none("pane.missing"));
            continue;
        }
        let restarted = !row.server.is_empty() && row.server != server;
        let mut want = row.session.as_str();
        if want.is_empty() {
            // A row written before sessions were recorded.
            let name = if row.name.is_empty() {
                &row.id
            } else {
                &row.name
            };
            want = match first(&row.pane) {
                Some(other) if of(name).is_empty() => other,
                _ => name,
            };
        } else if of(want).is_empty() && !restarted && !row.server.is_empty() {
            // Renamed, on the same tmux server.
            want = first(&row.pane).map_or(want, String::as_str);
        }
        // A pane that has died is left for a live one of the same session, when
        // there is one: a seat restarted in a new window of its session.
        let kept = panes.get(&row.pane).is_some_and(|p| {
            p.sessions.iter().any(|s| s == want)
                && !(p.dead && of(want).iter().any(|id| !panes[*id].dead))
        });
        if !restarted && kept && !claimed.contains(row.pane.as_str()) {
            claimed.insert(&row.pane);
            out.insert(
                row.id.clone(),
                Place {
                    pane: row.pane.clone(),
                    rule: "",
                    session: want.into(),
                    server: server.into(),
                },
            );
        } else {
            moved.push((row, want));
        }
    }
    // Rows whose pane is gone take what their session has that no other row holds.
    for (row, want) in moved {
        let mut free = Vec::new();
        let mut dead = false;
        for &id in of(want) {
            if panes[id].dead {
                dead = true;
            } else if !claimed.contains(id) {
                free.push(id);
            }
        }
        let place = match free[..] {
            [id] => {
                claimed.insert(id);
                Place {
                    pane: id.into(),
                    rule: "",
                    session: want.into(),
                    server: server.into(),
                }
            }
            [] => none(if dead { "pane.dead" } else { "pane.missing" }),
            _ => Place {
                pane: String::new(),
                rule: "pane.ambiguous",
                session: want.into(),
                server: server.into(),
            },
        };
        out.insert(row.id.clone(), place);
    }
    out
}
