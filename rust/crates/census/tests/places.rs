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
