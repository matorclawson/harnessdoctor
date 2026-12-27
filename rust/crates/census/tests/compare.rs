//! `contracts/v1/collector/compare.json`. The Go program runs the same file.

mod json;

use std::collections::BTreeMap;

use harnessdoctor_census::compare::{compare, unexpected, Observed};
use harnessdoctor_census::places::Row;
use harnessdoctor_census::{Report, Seat};
use json::Json;

fn text<'a>(object: &'a Json, key: &str) -> &'a str {
    object.object().get(key).map_or("", Json::text)
}

fn one_of(value: &str, among: &[&'static str]) -> &'static str {
    among
        .iter()
        .find(|v| **v == value)
        .unwrap_or_else(|| panic!("unknown: {value}"))
}

#[test]
fn comparison() {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../contracts/v1/collector/compare.json"
    );
    let cases = json::parse(&std::fs::read_to_string(path).unwrap());
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let rows: Vec<Row> = case["rows"]
            .list()
            .iter()
            .map(|r| Row {
                id: text(r, "id").into(),
                name: text(r, "name").into(),
                session: text(r, "session").into(),
                pane: text(r, "pane").into(),
                ..Row::default()
            })
            .collect();
        let observed: Vec<Observed> = rows
            .iter()
            .map(|row| {
                let seen = case["seen"].object().get(&row.id);
                Observed {
                    row,
                    state: seen.map_or("", |s| text(s, "state")),
                    rule: seen.map_or("", |s| text(s, "rule")),
                }
            })
            .collect();
        let report = Report {
            seats: case["seats"]
                .list()
                .iter()
                .map(|s| Seat {
                    name: s["name"].bytes(),
                    kind: one_of(s["kind"].text(), &["seat", "job", "helper"]),
                    runner: one_of(
                        s["runner"].text(),
                        &["running", "stopped", "no-runner", "unclear", "none"],
                    ),
                    evidence: s["evidence"].list().iter().map(Json::bytes).collect(),
                })
                .collect(),
            ..Report::default()
        };
        let got = compare(&observed, &report);
        let want = case["want"].list();
        assert_eq!(got.len(), want.len(), "{name}: {got:?}");
        for (got, want) in got.iter().zip(want) {
            let evidence: Vec<Vec<u8>> = want["evidence"].list().iter().map(Json::bytes).collect();
            assert_eq!(
                (
                    &got.name[..],
                    &got.row[..],
                    &got.board[..],
                    &got.rule[..],
                    got.census,
                    &got.evidence,
                    got.agrees,
                ),
                (
                    text(want, "name").as_bytes(),
                    text(want, "row"),
                    text(want, "board"),
                    text(want, "rule"),
                    text(want, "census"),
                    &evidence,
                    want["agrees"].flag(),
                ),
                "{name}"
            );
        }
        let expected: BTreeMap<Vec<u8>, Vec<u8>> = case["expected"]
            .object()
            .iter()
            .map(|(k, v)| (k.clone().into_bytes(), v.bytes()))
            .collect();
        let unmet: Vec<&[u8]> = case["unmet"]
            .list()
            .iter()
            .map(|v| v.text().as_bytes())
            .collect();
        assert_eq!(unexpected(&expected, &got), unmet, "{name}");
    }
}
