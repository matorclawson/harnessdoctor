//! `contracts/v1/collector/follow.json`: hand-registered rows while following.
//! The Go program runs the same file.

mod json;

use harnessdoctor_census::follow::{follow, parse_panes, Entry, Inventory, Live, Refused};
use harnessdoctor_census::places::Row;

fn text(object: &json::Json, key: &str) -> String {
    object
        .object()
        .get(key)
        .map_or("", json::Json::text)
        .to_owned()
}

fn flag(object: &json::Json, key: &str) -> bool {
    object.object().get(key).is_some_and(json::Json::flag)
}

fn entries(inventory: &json::Json, key: &str) -> Vec<Entry> {
    let Some(rows) = inventory.object().get(key) else {
        return Vec::new();
    };
    rows.list()
        .iter()
        .map(|r| Entry {
            row: Row {
                id: text(r, "id"),
                name: text(r, "name"),
                pane: text(r, "pane"),
                session: text(r, "session"),
                server: text(r, "tmux"),
                followed: flag(r, "followed"),
            },
            cli: text(r, "cli"),
            host: text(r, "host"),
        })
        .collect()
}

fn new_id(_server: &str, pane: &str) -> String {
    format!("pane-{}", pane.trim_start_matches('%'))
}

#[test]
fn following() {
    let path = format!(
        "{}/../../../contracts/v1/collector/follow.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let held = &case["inventory"];
        let inventory = Inventory {
            follow: flag(held, "follow"),
            server: text(held, "tmuxServer"),
            rows: entries(held, "sessions"),
            parked: entries(held, "parked"),
        };
        let panes: Vec<Live> = case["panes"]
            .list()
            .iter()
            .map(|p| Live {
                id: text(p, "id"),
                session: text(p, "session"),
                active: flag(p, "active"),
                ..Live::default()
            })
            .collect();
        let after = follow(&inventory, case["server"].text(), &panes, "h", new_id)
            .expect(name)
            .unwrap_or(inventory);
        let got: Vec<_> = after
            .rows
            .iter()
            .map(|e| (e.row.id.clone(), e.row.pane.clone(), e.row.session.clone()))
            .collect();
        let want: Vec<_> = case["expect"]["sessions"]
            .list()
            .iter()
            .map(|r| (text(r, "id"), text(r, "pane"), text(r, "session")))
            .collect();
        assert_eq!(got, want, "{name}");
        let parked: Vec<&str> = after.parked.iter().map(|e| e.row.id.as_str()).collect();
        let want: Vec<&str> = case["expect"]["parked"]
            .list()
            .iter()
            .map(json::Json::text)
            .collect();
        assert_eq!(parked, want, "{name}");
    }
}

/// What the cases do not reach: the listing, rows that following adds, turning
/// it off, and an inventory that would not load.
#[test]
fn added_rows_and_switching_off() {
    let (server, panes) = parse_panes(
        "9.1\t%1\t11\t0\t2.1.0\twork\n9.1\t%2\t11\t1\tsh\tgone\n9.1\t%3\t10\t0\tcodex\tother\nnonsense",
    );
    assert_eq!((server.as_str(), panes.len()), ("9.1", 2));
    let empty = Inventory {
        follow: true,
        ..Inventory::default()
    };
    let added = follow(&empty, &server, &panes, "h", new_id)
        .unwrap()
        .unwrap();
    let [only] = added.rows.as_slice() else {
        panic!("{added:?}");
    };
    assert_eq!(
        (
            only.row.id.as_str(),
            only.row.name.as_str(),
            only.cli.as_str()
        ),
        ("pane-1", "work", "Claude Code")
    );
    assert!(only.row.followed && only.row.session.is_empty());
    assert!(follow(&added, &server, &panes, "h", new_id)
        .unwrap()
        .is_none());
    let off = Inventory {
        follow: false,
        ..added.clone()
    };
    let off = follow(&off, "", &[], "h", new_id).unwrap().unwrap();
    assert!(off.rows.is_empty() && off.server.is_empty());
    // The same rows twice over do not load.
    let mut twice = Inventory {
        follow: false,
        ..added
    };
    twice.rows[0].row.followed = false;
    twice.rows.push(twice.rows[0].clone());
    assert_eq!(follow(&twice, "", &[], "h", new_id).unwrap_err(), Refused);
}

#[test]
fn a_parked_rows_id_is_not_taken() {
    let parked = Entry {
        row: Row {
            id: "pane-9".to_owned(),
            pane: "%2".to_owned(),
            session: "away".to_owned(),
            ..Row::default()
        },
        cli: "Codex".to_owned(),
        host: "h".to_owned(),
    };
    let held = Inventory {
        follow: true,
        server: "1.1".to_owned(),
        parked: vec![parked],
        ..Inventory::default()
    };
    let other = Live {
        id: "%9".to_owned(),
        session: "other".to_owned(),
        active: true,
        ..Live::default()
    };
    // Two sweeps while the session is away: nothing is added under its ID.
    for _ in 0..2 {
        let after = follow(&held, "1.1", std::slice::from_ref(&other), "h", new_id);
        assert!(after.unwrap().is_none());
    }
    let back = Live {
        id: "%4".to_owned(),
        session: "away".to_owned(),
        active: true,
        ..Live::default()
    };
    let after = follow(&held, "1.1", &[other, back], "h", new_id)
        .unwrap()
        .unwrap();
    let rows: Vec<_> = after
        .rows
        .iter()
        .map(|e| (e.row.id.as_str(), e.row.pane.as_str()))
        .collect();
    assert_eq!(rows, [("pane-9", "%4")]);
    assert!(after.parked.is_empty());
}

/// A parked row is stored unjudged. One that Go's reader would reject must not
/// return as an active row.
#[test]
fn a_returning_row_is_judged() {
    let back = Live {
        id: "%4".to_owned(),
        session: "away".to_owned(),
        active: true,
        ..Live::default()
    };
    let returns = |id: &str, host: &str, cli: &str| {
        let parked = Entry {
            row: Row {
                id: id.to_owned(),
                pane: "%2".to_owned(),
                session: "away".to_owned(),
                ..Row::default()
            },
            cli: cli.to_owned(),
            host: host.to_owned(),
        };
        let held = Inventory {
            follow: true,
            server: "1.1".to_owned(),
            parked: vec![parked],
            ..Inventory::default()
        };
        follow(&held, "1.1", std::slice::from_ref(&back), "h", new_id)
            .map(|after| after.map(|a| a.rows.len()))
    };
    assert_eq!(returns("editor", "h", "Claude Code"), Ok(Some(1)));
    let long = "a".repeat(81);
    for (id, host, cli) in [
        ("editor", "host name", "Codex"),
        ("editor", "", "Codex"),
        ("an editor", "h", "Codex"),
        ("..", "h", "Codex"),
        (&long, "h", "Codex"),
        ("editor", "h", ""),
        ("editor", "h", "Some Harness"),
    ] {
        assert_eq!(
            returns(id, host, cli),
            Err(Refused),
            "{id:?} {host:?} {cli:?}"
        );
    }
}
