//! `contracts/v1/collector/liveness.json`: a harness that is not in the recorded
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
fn liveness() {
    let path = format!(
        "{}/../../../contracts/v1/collector/liveness.json",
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
                (text(p, "id"), sampled)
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
        for (id, want) in case["want"].object() {
            let got = &got[id];
            assert_eq!(
                (got.state.as_str(), got.rule.as_str(), got.closed),
                (
                    text(want, "state").as_str(),
                    text(want, "rule").as_str(),
                    flag(want, "closed")
                ),
                "{name}: {id}"
            );
            for (key, got) in [("pane", &got.pane), ("cli", &got.cli)] {
                let want = text(want, key);
                assert!(want.is_empty() || *got == want, "{name}: {id} {key} {got}");
            }
        }
    }
}
