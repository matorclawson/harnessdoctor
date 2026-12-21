//! Where each hand-registered row's session is in one tmux sweep: a pane, or
//! why none. Port of `locate` in `panes.go`; the cases are
//! `contracts/v1/collector/places.json`.

use std::collections::{BTreeMap, BTreeSet};

use crate::find::{Placement, SampledPane, Target};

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
        if !restarted && is_in(&t.pane, &want) && !claimed.contains(t.pane.as_str()) {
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
