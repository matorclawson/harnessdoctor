//! `contracts/v1/collector/agreement.json`: a harness that is not in the recorded
//! pane. The Go program runs the same file.

mod json;

use std::collections::BTreeMap;

use harnessdoctor_census::follow::Entry;
use harnessdoctor_census::liveness::{judge, Sampled, Sweep};
use harnessdoctor_census::places::Row;
use harnessdoctor_census::{fields, Process};

fn text(object: &json::Json, key: &str) -> String {
    object
        .object()
        .get(key)
        .map_or("", json::Json::text)
        .to_owned()
}

fn number(object: &json::Json, key: &str) -> i64 {
    object.object().get(key).map_or(0, json::Json::number)
}

fn flag(object: &json::Json, key: &str) -> bool {
    object.object().get(key).is_some_and(json::Json::flag)
}

fn list<'a>(object: &'a json::Json, key: &str) -> &'a [json::Json] {
    object.object().get(key).map_or(&[], json::Json::list)
}

#[test]
fn agreement() {
    let path = format!(
        "{}/../../../contracts/v1/collector/agreement.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let rows: Vec<Entry> = list(case, "rows")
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
            .collect();
        let panes: BTreeMap<String, Sampled> = list(case, "panes")
            .iter()
            .map(|p| {
                let sampled = Sampled {
                    pid: number(p, "pid"),
                    dead: flag(p, "dead"),
                    sessions: vec![text(p, "session")],
                    state: "working".to_owned(),
                    rule: "screen".to_owned(),
                    ..Sampled::default()
                };
                (text(p, "pane"), sampled)
            })
            .collect();
        let table: Vec<Process> = list(case, "processes")
            .iter()
            .map(|p| Process {
                pid: number(p, "pid"),
                parent: number(p, "parent"),
                name: text(p, "name").into_bytes(),
                args: fields(text(p, "command").as_bytes()),
                foreign: flag(p, "foreign"),
            })
            .collect();
        let sweep = Sweep {
            available: !flag(case, "noTmux"),
            problem: "tmux.failed",
            server: "now",
            panes,
            processes: (!flag(case, "noProcesses")).then_some(table.as_slice()),
        };
        let got = judge(&rows, &sweep, 1_800_000_000);

        use harnessdoctor_census::{
            compare::{compare, Observed},
            take_census, Pane,
        };
        let panes: Vec<_> = sweep
            .panes
            .iter()
            .map(|(id, p)| Pane {
                pane: id.as_bytes().to_vec(),
                session: p.sessions[0].as_bytes().to_vec(),
                pid: p.pid,
                dead: p.dead,
                socket: vec![],
            })
            .collect();
        let observed: Vec<_> = rows
            .iter()
            .map(|entry| {
                let state = &got[&entry.row.id];
                Observed {
                    row: &entry.row,
                    state: &state.state,
                    rule: &state.rule,
                }
            })
            .collect();
        let report = compare(&observed, &take_census(&table, &panes));
        assert_eq!(report.len(), case["want"].object().len(), "{name}");
        for row in report {
            let id = std::str::from_utf8(&row.name).unwrap();
            let expected = &case["want"][id];
            assert_eq!(row.board, expected["state"].text(), "{name} {id}");
            assert_eq!(row.census, expected["census"].text(), "{name} {id}");
            assert!(row.agrees, "{name} {id}");
        }
    }
}
