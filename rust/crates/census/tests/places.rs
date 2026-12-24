//! `contracts/v1/collector/places.json`: where a session is. The Go program runs
//! the same file.

mod json;

use std::collections::BTreeMap;

use harnessdoctor_census::places::{locate, Listed, Row};
use json::Json;

#[test]
fn places() {
    let path = format!(
        "{}/../../../contracts/v1/collector/places.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let rows: Vec<Row> = case["rows"]
            .list()
            .iter()
            .map(|r| Row {
                id: r["id"].text().into(),
                name: r["name"].text().into(),
                pane: r["pane"].text().into(),
                session: r["session"].text().into(),
                server: r["tmux"].text().into(),
                followed: r["followed"].flag(),
            })
            .collect();
        let panes: BTreeMap<String, Listed> = case["panes"]
            .list()
            .iter()
            .map(|p| {
                let sessions = p["sessions"].list().iter().map(|s| s.text().into());
                let listed = Listed {
                    sessions: sessions.collect(),
                    dead: p["dead"].flag(),
                };
                (p["id"].text().into(), listed)
            })
            .collect();
        let got = locate(&rows, case["server"].text(), &panes);
        for (id, want) in case["expect"].object() {
            let found = got.get(id).cloned().unwrap_or_default();
            let name = case["name"].text();
            assert_eq!(found.pane, want["pane"].text(), "{name}: {id}");
            assert_eq!(found.rule, want["rule"].text(), "{name}: {id}");
            // Some cases say what is recorded beside the pane.
            for (field, value) in [("session", &found.session), ("server", &found.server)] {
                if want[field] != Json::Null {
                    assert_eq!(value, want[field].text(), "{name}: {id} {field}");
                }
            }
        }
    }
}

/// Only the port: Go gives the pane to the ordinary row when it comes first.
#[test]
fn a_followed_row_holds_its_pane_in_either_order() {
    let ordinary = Row {
        id: "a".into(),
        pane: "%1".into(),
        session: "s".into(),
        server: "10.1".into(),
        ..Row::default()
    };
    let followed = Row {
        id: "mine".into(),
        pane: "%1".into(),
        followed: true,
        ..Row::default()
    };
    let listed = Listed {
        sessions: vec!["s".into()],
        dead: false,
    };
    let panes = BTreeMap::from([("%1".into(), listed)]);
    for rows in [
        [ordinary.clone(), followed.clone()],
        [followed.clone(), ordinary.clone()],
    ] {
        let got = locate(&rows, "10.1", &panes);
        assert_eq!(
            (got["a"].pane.as_str(), got["a"].rule),
            ("", "pane.missing")
        );
        assert!(!got.contains_key("mine"));
    }
}
