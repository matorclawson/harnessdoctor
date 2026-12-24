//! What a sweep leaves behind: which rows of the inventory move to where their
//! sessions were found, and what a screen that could not be captured is called.
//! These are the port of `rememberPlaces` and the capture failures in
//! `panes.go`; the cases are `contracts/v1/collector/records.json` and
//! `captures.json`.
//!
//! Writing the inventory file, and leaving alone a row edited since the sweep
//! read it, are the collector's and are not ported.

use std::collections::BTreeMap;

use crate::places::{Place, Row};

/// The rows to rewrite, by ID, each with the pane, session and server it now
/// has. A row moves whole or not at all. `rows` is every row in use with its
/// host, and `places` what the sweep found.
pub fn moves<'a>(
    rows: &[(&str, &Row)],
    places: &'a BTreeMap<String, Place>,
) -> BTreeMap<String, &'a Place> {
    let mut moving: BTreeMap<usize, &Place> = rows
        .iter()
        .enumerate()
        .filter_map(|(i, (_, row))| {
            let p = places.get(&row.id)?;
            let changed =
                (&row.session, &row.server, &row.pane) != (&p.session, &p.server, &p.pane);
            (p.rule.is_empty() && changed).then_some((i, p))
        })
        .collect();
    // Two rows may not name one pane. Judge by where every row would end up, so
    // that rows can exchange panes; a refused row stays where it is, which can
    // refuse another in turn.
    loop {
        let mut ends: BTreeMap<(&str, &str), usize> = BTreeMap::new();
        for (i, (host, row)) in rows.iter().enumerate() {
            let pane = moving.get(&i).map_or(&row.pane, |p| &p.pane);
            *ends.entry((host, pane.as_str())).or_default() += 1;
        }
        let before = moving.len();
        moving.retain(|&i, p| {
            let (host, row) = rows[i];
            p.pane == row.pane || ends[&(host, p.pane.as_str())] == 1
        });
        if moving.len() == before {
            break;
        }
    }
    moving
        .into_iter()
        .map(|(i, p)| (rows[i].1.id.clone(), p))
        .collect()
}

/// The rule of a pane that tmux listed and then gave no screen of.
pub fn capture_failed(timed_out: bool) -> &'static str {
    if timed_out {
        "tmux.timeout"
    } else {
        "capture.unavailable"
    }
}
