//! Where a hand-registered row's session is in one sweep: a pane, or why none.
//! The port of `locate` in `panes.go`; the cases are
//! `contracts/v1/collector/places.json`.

use std::collections::{BTreeMap, BTreeSet};

/// The fields of an inventory row that placing reads.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Row {
    pub id: String,
    /// The harness the row says runs it: "Codex", "Claude Code" or another.
    pub cli: String,
    pub name: String,
    pub pane: String,
    pub session: String,
    /// The tmux server the row was last found on.
    pub server: String,
    /// Added by following: it keeps its pane and is placed by no sweep.
    pub followed: bool,
}

/// A pane of the sweep and the sessions it belongs to.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct SampledPane {
    pub pid: i64,
    pub dead: bool,
    /// What the screen was read as.
    pub state: String,
    pub rule: String,
    pub sessions: Vec<String>,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Placement {
    pub pane: String,
    pub rule: String,
    pub session: String,
    pub server: String,
}

fn rule(rule: &str) -> Placement {
    Placement {
        rule: rule.to_string(),
        ..Placement::default()
    }
}

/// Finds the pane of every hand-registered row, by session name.
pub fn locate(
    rows: &[Row],
    server: &str,
    panes: &BTreeMap<String, SampledPane>,
) -> BTreeMap<String, Placement> {
    // Session name to its pane IDs, in order.
    let mut sessions: BTreeMap<&str, Vec<&str>> = BTreeMap::new();
    for (id, p) in panes {
        for s in &p.sessions {
            sessions.entry(s).or_default().push(id);
        }
    }
    for ids in sessions.values_mut() {
        ids.sort_unstable();
    }
    let named = |session: &str| sessions.get(session).map_or(0, Vec::len);
    let in_session = |pane: &str, session: &str| {
        panes
            .get(pane)
            .is_some_and(|p| p.sessions.iter().any(|s| s == session))
    };
    let mut out = BTreeMap::new();
    let mut claimed: BTreeSet<&str> = BTreeSet::new();
    let mut moved: Vec<(&Row, String)> = Vec::new();
    for t in rows {
        if t.followed {
            claimed.insert(&t.pane);
            continue;
        }
        if t.pane.is_empty() {
            // Listed for its mail listener alone.
            out.insert(t.id.clone(), rule("pane.missing"));
            continue;
        }
        let restarted = !t.server.is_empty() && t.server != server;
        let mut want = t.session.clone();
        if want.is_empty() {
            // A row written before sessions were recorded.
            let name = if t.name.is_empty() { &t.id } else { &t.name };
            want = match panes.get(&t.pane) {
                Some(own) if !(in_session(&t.pane, name) || named(name) > 0) => {
                    own.sessions[0].clone()
                }
                _ => name.clone(),
            };
        } else if named(&want) == 0 && !restarted && !t.server.is_empty() {
            if let Some(own) = panes.get(&t.pane) {
                // Renamed, on the same tmux server.
                want = own.sessions[0].clone();
            }
        }
        if !restarted && in_session(&t.pane, &want) && !claimed.contains(t.pane.as_str()) {
            claimed.insert(&t.pane);
            out.insert(
                t.id.clone(),
                Placement {
                    pane: t.pane.clone(),
                    session: want,
                    server: server.to_string(),
                    ..Placement::default()
                },
            );
            continue;
        }
        moved.push((t, want));
    }
    // Rows whose pane is gone take what their session has that no other row holds.
    for (t, want) in moved {
        let mut free: Vec<&str> = Vec::new();
        let mut dead = false;
        for id in sessions.get(want.as_str()).into_iter().flatten() {
            if panes[*id].dead {
                dead = true;
            } else if !claimed.contains(id) {
                free.push(id);
            }
        }
        let placement = match free.len() {
            1 => {
                claimed.insert(free[0]);
                Placement {
                    pane: free[0].to_string(),
                    session: want,
                    server: server.to_string(),
                    ..Placement::default()
                }
            }
            0 if dead => rule("pane.dead"),
            0 => rule("pane.missing"),
            _ => Placement {
                rule: "pane.ambiguous".to_string(),
                session: want,
                server: server.to_string(),
                ..Placement::default()
            },
        };
        out.insert(t.id.clone(), placement);
    }
    out
}
