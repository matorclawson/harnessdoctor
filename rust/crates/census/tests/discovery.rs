//! `contracts/v1/collector/discovery.json`: rows for what nobody registered. The
//! Go program runs the same file.

mod json;

use std::collections::BTreeMap;

use harnessdoctor_census::discovery::unregistered;
use harnessdoctor_census::follow::Entry;
use harnessdoctor_census::liveness::Sampled;
use harnessdoctor_census::places::Row;
use harnessdoctor_census::{fields, Process};
use json::Json;

fn text(object: &Json, key: &str) -> String {
    object.object().get(key).map_or("", Json::text).to_owned()
}

fn flag(object: &Json, key: &str) -> bool {
    object.object().get(key).is_some_and(Json::flag)
}

#[test]
fn discovery() {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../contracts/v1/collector/discovery.json"
    );
    let cases = json::parse(&std::fs::read_to_string(path).unwrap());
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let rows: Vec<Entry> = case["rows"]
            .list()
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
        let panes: BTreeMap<String, Sampled> = case["panes"]
            .list()
            .iter()
            .map(|p| {
                let sampled = Sampled {
                    pid: p["pid"].number(),
                    dead: flag(p, "dead"),
                    sessions: vec![text(p, "session")],
                    ..Sampled::default()
                };
                (text(p, "id"), sampled)
            })
            .collect();
        let table: Vec<Process> = case["processes"]
            .list()
            .iter()
            .map(|p| Process {
                pid: p["pid"].number(),
                parent: p["parent"].number(),
                name: text(p, "name").into_bytes(),
                args: fields(text(p, "command").as_bytes()),
                foreign: flag(p, "foreign"),
            })
            .collect();
        let got = unregistered(&rows, "now", &panes, &table, "h");
        for (key, got) in [("keep", got.keep), ("passing", got.passing)] {
            let got: Vec<String> = got
                .iter()
                .map(|e| {
                    let row = format!("{} {} {}", e.row.id, e.cli, e.row.pane);
                    row.trim().to_owned()
                })
                .collect();
            let want: Vec<&str> = case[key].list().iter().map(Json::text).collect();
            assert_eq!(got, want, "{name}: {key}");
        }
    }
}
