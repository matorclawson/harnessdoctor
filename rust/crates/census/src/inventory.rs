//! The inventory as a sweep takes it: the rows `parseInventory` of
//! `onboarding.go` accepts, less what `consented` of `follow.go` withholds. The
//! cases are `contracts/v1/collector/inventory.json`.
//!
//! Two differences from Go. Only the settings named here are read, so a wrong
//! type in another one refuses nothing. And the reader is the stricter one of
//! `json`: a name given twice is refused, where Go merges the two, and so is a byte that
//! is not UTF-8 or an unpaired surrogate, where Go replaces it.

use std::collections::{BTreeMap, BTreeSet};
use std::path::PathBuf;

use crate::follow::{is_pane, Entry};
use crate::json::{decode, fields, Read};
use crate::places::Row;

fn text(value: Option<&Read>) -> Result<String, String> {
    match value {
        None | Some(Read::Null) => Ok(String::new()),
        Some(Read::Text(s)) => Ok(s.clone()),
        _ => Err("not a string".into()),
    }
}

fn flag(value: Option<&Read>) -> Result<bool, String> {
    match value {
        None | Some(Read::Null) => Ok(false),
        Some(Read::Bool(b)) => Ok(*b),
        _ => Err("not true or false".into()),
    }
}

fn whole(value: Option<&Read>) -> Result<i64, String> {
    match value {
        None | Some(Read::Null) => Ok(0),
        Some(Read::Number(n)) => n.parse().map_err(|_| format!("{n} is not a whole number")),
        _ => Err("not a number".into()),
    }
}

fn fraction(value: Option<&Read>) -> Result<f64, String> {
    match value {
        None | Some(Read::Null) => Ok(0.0),
        Some(Read::Number(n)) => n
            .parse()
            .ok()
            .filter(|n: &f64| n.is_finite())
            .ok_or_else(|| format!("{n} is out of range")),
        _ => Err("not a number".into()),
    }
}

/// The rows of one list, and nothing for a list that is not given. An empty
/// list is one that is given, as in Go.
fn list(value: Option<&Read>) -> Result<Option<Vec<Entry>>, String> {
    let items = match value {
        None | Some(Read::Null) => return Ok(None),
        Some(Read::List(items)) => items,
        _ => return Err("not a list".into()),
    };
    let names = [
        "id", "cli", "host", "pane", "name", "session", "tmux", "followed",
    ];
    items
        .iter()
        .map(|item| {
            let f = fields(item, &names)?;
            Ok(Entry {
                row: Row {
                    id: text(f[0])?,
                    pane: text(f[3])?,
                    name: text(f[4])?,
                    session: text(f[5])?,
                    server: text(f[6])?,
                    followed: flag(f[7])?,
                },
                cli: text(f[1])?,
                host: text(f[2])?,
            })
        })
        .collect::<Result<_, String>>()
        .map(Some)
}

fn valid(s: &str) -> bool {
    crate::valid_id(s.as_bytes())
}

/// Whether an ID, host and harness can be reported.
fn named(e: &Entry) -> bool {
    valid(&e.row.id) && valid(&e.host) && (e.cli == "Claude Code" || valid(&e.cli))
}

/// The settings by which a comparison reads transcripts: `findLogs`, and of each
/// row its `window` and the `log` it is configured with.
#[derive(Debug, Default)]
pub struct Logs {
    pub find: bool,
    pub windows: BTreeMap<String, i64>,
    pub configured: BTreeMap<String, PathBuf>,
}

/// Those settings of an inventory that [`load`] accepts. A wrong type among them
/// refuses it, as in Go.
pub fn logs(source: &[u8]) -> Result<Logs, String> {
    let file = decode(source)?;
    let names = ["findLogs", "seats", "sessions", "discovered", "follow"];
    let top = fields(&file, &names)?;
    let follow = flag(top[4])?;
    let mut logs = Logs {
        find: flag(top[0])?,
        ..Logs::default()
    };
    for (at, list) in top.iter().enumerate().take(4).skip(1) {
        let Some(Read::List(items)) = list else {
            continue;
        };
        for item in items {
            let f = fields(item, &["id", "window", "log", "followed"])?;
            let (id, window, log) = (text(f[0])?, whole(f[1])?, text(f[2])?);
            // A row withheld from the sweep has no say in it.
            if flag(f[3])? && !follow {
                continue;
            }
            // A discovered row is not configured by anyone.
            if at < 3 && !log.is_empty() {
                logs.configured.insert(id.clone(), log.into());
            }
            logs.windows.entry(id).or_insert(window);
        }
    }
    Ok(logs)
}

/// The rows to sweep, or why the inventory does not load.
pub fn read(source: &[u8]) -> Result<Vec<Entry>, String> {
    load(source).map(|(rows, _)| rows)
}

/// The rows to sweep, and whether the machine is to be looked at for rows it
/// lacks: discovery on and following off.
pub fn load(source: &[u8]) -> Result<(Vec<Entry>, bool), String> {
    let file = decode(source)?;
    let top = fields(
        &file,
        &[
            "seats",
            "sessions",
            "discovered",
            "follow",
            "discover",
            "staleSeconds",
            "loopSamples",
            "alertSeconds",
            "contextTokens",
            "idleSeconds",
            "contextFraction",
        ],
    )?;
    let (seats, sessions) = (list(top[0])?, list(top[1])?);
    let found = list(top[2])?.unwrap_or_default();
    let (follow, discover) = (flag(top[3])?, flag(top[4])?);
    if seats.is_some() && sessions.is_some() {
        return Err("choose one session inventory key".into());
    }
    let mut rows = seats.or(sessions).unwrap_or_default();
    let (stale, loops, alert) = (whole(top[5])?, whole(top[6])?, whole(top[7])?);
    let (tokens, idle) = (whole(top[8])?, whole(top[9])?);
    let part = fraction(top[10])?;
    if tokens < 0 || idle < 0 || stale <= 0 || part <= 0.0 || part > 1.0 || loops < 2 || alert <= 0
    {
        return Err("invalid thresholds".into());
    }
    let mut ids = BTreeSet::new();
    let mut panes = BTreeSet::new();
    for e in &rows {
        if !is_pane(&e.row.pane) || !panes.insert((e.host.clone(), e.row.pane.clone())) {
            return Err(format!(
                "session {:?} needs a unique %N pane on its host",
                e.row.id
            ));
        }
        if !e.row.name.is_empty() && !valid(&e.row.name) {
            return Err("invalid session name".into());
        }
        if !named(e) || !ids.insert(e.row.id.clone()) {
            return Err("invalid session configuration".into());
        }
    }
    // Discovered rows are in use only while discovery is on and following does
    // not keep the list, and never one that a registered row contradicts.
    if discover && !follow {
        for e in found {
            let pane = (e.host.clone(), e.row.pane.clone());
            if named(&e)
                && is_pane(&e.row.pane)
                && !ids.contains(&e.row.id)
                && !panes.contains(&pane)
            {
                ids.insert(e.row.id.clone());
                panes.insert(pane);
                rows.push(e);
            }
        }
    }
    if !follow {
        // Rows following added, and the names it set, are withheld.
        rows.retain(|e| !e.row.followed);
        for e in &mut rows {
            e.row.name.clear();
        }
    }
    Ok((rows, discover && !follow))
}
