//! Recording discovered rows in an inventory: the port of `addRows` in
//! `discover.go`. The cases are `contracts/v1/collector/add-rows.json`.
//!
//! Differences from Go. The inventory is read as [`load`] reads it, so what that
//! refuses is refused here, and so is a name given twice where the file is
//! rewritten. A string is written as Go writes one, not as the file had it
//! escaped. A row that is stale is known by its ID, harness, host, pane,
//! session and server.
//!
//! Locking and replacing the file are the collector's and are not ported.

use std::collections::BTreeSet;

use crate::discovery::Found;
use crate::follow::Entry;
use crate::inventory::load;
use crate::json::{decode, fields, rewrite, Read};

/// The inventory would not load, before the rows are added or after.
#[derive(Debug, PartialEq, Eq)]
pub struct Refused;

type Members = Vec<(String, Read)>;

/// Where found rows are kept, apart from the registered ones.
const FOUND: &str = "discovered";

/// The inventory `source` with the rows of `found` that it still lacks, or
/// nothing where it gains none or no longer asks for any.
pub fn add_rows(source: &[u8], found: &Found) -> Result<Option<Vec<u8>>, Refused> {
    let (_, looking) = load(source).map_err(|_| Refused)?;
    if !looking {
        return Ok(None);
    }
    let file = decode(source).map_err(|_| Refused)?;
    once(&file, true)?;
    let Read::Object(mut top) = file else {
        return Err(Refused);
    };
    let key = top
        .iter()
        .map(|(k, _)| k)
        .find(|k| same(k, "sessions") || same(k, "seats"))
        .map_or_else(|| "sessions".to_owned(), String::clone);
    let registered = take(&mut top, &key)?;
    // An absent list is written empty, and one given as `null` stays so.
    let null = matches!(registered, Some(None));
    let mut lists = [
        registered.flatten().unwrap_or_default(),
        // Under any spelling the loader takes, and written under one.
        take(&mut top, FOUND)?.flatten().unwrap_or_default(),
    ];
    let mut used: BTreeSet<String> = BTreeSet::new();
    for row in lists.iter().flatten() {
        used.insert(row_of(row)?.row.pane);
    }
    let mut added = false;
    'kept: for new in &found.keep {
        // The inventory may have been edited since the sweep read it. Only a
        // row the sweep saw as stale, and unchanged since, gives up its number.
        let mut yields = Vec::new();
        for (list, rows) in lists.iter().enumerate() {
            for (at, row) in rows.iter().enumerate() {
                let old = row_of(row)?;
                if old.row.id == new.row.id {
                    continue 'kept;
                }
                if old.row.pane != new.row.pane || old.host != new.host {
                    continue;
                }
                if !found.stale.iter().any(|stale| unchanged(stale, &old)) {
                    continue 'kept;
                }
                yields.push((list, at, old));
            }
        }
        for (list, at, old) in yields {
            let session = [&old.row.session, &old.row.name, &old.row.id]
                .into_iter()
                .find(|s| !s.is_empty());
            // A row that was matched by its pane is an object.
            if let Read::Object(row) = &mut lists[list][at] {
                set(row, "session", session.map_or("", String::as_str));
                set(row, "pane", &retired(&mut used));
            }
        }
        let mut row = Members::new();
        for (name, value) in [
            ("id", &new.row.id),
            ("cli", &new.cli),
            ("host", &new.host),
            ("pane", &new.row.pane),
            ("session", &new.row.session),
            ("tmux", &new.row.server),
        ] {
            set(&mut row, name, value);
        }
        lists[1].push(Read::Object(row));
        used.insert(new.row.pane.clone());
        added = true;
    }
    if !added {
        return Ok(None);
    }
    let [mut registered, mut discovered] = lists;
    for row in registered.iter_mut().chain(&mut discovered) {
        if let Read::Object(row) = row {
            row.sort_by(|a, b| a.0.cmp(&b.0));
        }
    }
    let registered = if null && registered.is_empty() {
        Read::Null
    } else {
        Read::List(registered)
    };
    top.push((key, registered));
    top.push((FOUND.to_owned(), Read::List(discovered)));
    top.sort_by(|a, b| a.0.cmp(&b.0));
    let next = rewrite(&Read::Object(top));
    load(&next).map_err(|_| Refused)?;
    Ok(Some(next))
}

/// Whether Go takes `key` for `name`: any case, with the long s and the Kelvin
/// sign.
fn same(key: &str, name: &str) -> bool {
    key.replace('\u{17f}', "s")
        .replace('\u{212a}', "k")
        .eq_ignore_ascii_case(name)
}

/// No object gives a name twice, as the loader takes names: in any case. At the
/// top the two keys of the registered list count as one name. A rewrite sorts
/// names, and Go's keeps one of two, so the loader could otherwise take another
/// value.
fn once(value: &Read, top: bool) -> Result<(), Refused> {
    match value {
        Read::List(items) => items.iter().try_for_each(|item| once(item, false)),
        Read::Object(members) => {
            let mut names = BTreeSet::new();
            members.iter().try_for_each(|(name, value)| {
                let mut name = name
                    .replace('\u{17f}', "s")
                    .replace('\u{212a}', "k")
                    .to_ascii_lowercase();
                if top && name == "seats" {
                    name = "sessions".to_owned();
                }
                if !names.insert(name) {
                    return Err(Refused);
                }
                once(value, false)
            })
        }
        _ => Ok(()),
    }
}

/// The list under `name`, taken out: nothing where there is none, and nothing
/// within where it is `null`.
fn take(top: &mut Members, name: &str) -> Result<Option<Option<Vec<Read>>>, Refused> {
    let Some(at) = top.iter().position(|(k, _)| same(k, name)) else {
        return Ok(None);
    };
    match top.remove(at).1 {
        Read::Null => Ok(Some(None)),
        Read::List(rows) => Ok(Some(Some(rows))),
        _ => Err(Refused),
    }
}

/// What placing a row looks at.
fn row_of(row: &Read) -> Result<Entry, Refused> {
    let names = [
        "id", "cli", "host", "pane", "name", "session", "tmux", "followed",
    ];
    let f = fields(row, &names).map_err(|_| Refused)?;
    let text = |i: usize| match f[i] {
        None | Some(Read::Null) => Ok(String::new()),
        Some(Read::Text(s)) => Ok(s.clone()),
        _ => Err(Refused),
    };
    let mut entry = Entry::default();
    entry.row.id = text(0)?;
    entry.cli = text(1)?;
    entry.host = text(2)?;
    entry.row.pane = text(3)?;
    entry.row.name = text(4)?;
    entry.row.session = text(5)?;
    entry.row.server = text(6)?;
    entry.row.followed = match f[7] {
        None | Some(Read::Null) => false,
        Some(Read::Bool(b)) => *b,
        _ => return Err(Refused),
    };
    Ok(entry)
}

/// The name is left out: the rows a sweep reads have none unless following.
fn unchanged(stale: &Entry, now: &Entry) -> bool {
    let key = |e: &Entry| {
        (
            e.row.id.clone(),
            e.cli.clone(),
            e.host.clone(),
            e.row.pane.clone(),
            e.row.session.clone(),
            e.row.server.clone(),
            e.row.followed,
        )
    };
    key(stale) == key(now)
}

/// Gives a row one field of this name, or none where the value is empty.
fn set(row: &mut Members, name: &str, value: &str) {
    row.retain(|(k, _)| !same(k, name));
    if !value.is_empty() {
        row.push((name.to_owned(), Read::Text(value.to_owned())));
    }
}

/// A pane number no tmux server reaches. A row whose number another session now
/// has is given one; it keeps its ID, history and session.
fn retired(used: &mut BTreeSet<String>) -> String {
    let mut n = 900_000_000_u64;
    loop {
        let pane = format!("%{n}");
        if used.insert(pane.clone()) {
            return pane;
        }
        n += 1;
    }
}
