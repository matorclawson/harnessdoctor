//! `contracts/v1/collector/records.json` and `captures.json`. The Go program
//! runs the same files.

mod json;

use std::collections::BTreeMap;

use harnessdoctor_census::places::{Place, Row};
use harnessdoctor_census::records::{capture_failed, moves};

fn cases(file: &str) -> json::Json {
    let path = format!(
        "{}/../../../contracts/v1/collector/{file}",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    cases
}

fn text(object: &json::Json, key: &str) -> String {
    object
        .object()
        .get(key)
        .map_or("", json::Json::text)
        .to_owned()
}

#[test]
fn records() {
    for case in cases("records.json").list() {
        let name = case["name"].text();
        let rows: Vec<(String, Row)> = case["rows"]
            .list()
            .iter()
            .map(|r| {
                let row = Row {
                    id: text(r, "id"),
                    pane: text(r, "pane"),
                    session: text(r, "session"),
                    server: text(r, "tmux"),
                    ..Row::default()
                };
                (text(r, "host"), row)
            })
            .collect();
        let places: BTreeMap<String, Place> = case["places"]
            .object()
            .iter()
            .map(|(id, p)| {
                let place = Place {
                    pane: text(p, "pane"),
                    session: text(p, "session"),
                    server: text(p, "server"),
                    rule: "",
                };
                (id.clone(), place)
            })
            .collect();
        let listed: Vec<(&str, &Row)> = rows.iter().map(|(h, r)| (h.as_str(), r)).collect();
        let moved = moves(&listed, &places);
        let want = case["expect"].object();
        assert_eq!(rows.len(), want.len(), "{name}");
        for (_, row) in &rows {
            let got = moved
                .get(&row.id)
                .map_or((&row.pane, &row.session, &row.server), |p| {
                    (&p.pane, &p.session, &p.server)
                });
            let want = &want[&row.id];
            assert_eq!(
                got,
                (
                    &text(want, "pane"),
                    &text(want, "session"),
                    &text(want, "tmux")
                ),
                "{name}: {}",
                row.id
            );
        }
    }
}

#[test]
fn captures() {
    for case in cases("captures.json").list() {
        let timed_out = match case["failure"].text() {
            "timeout" => true,
            "error" => false,
            other => panic!("{other}"),
        };
        assert_eq!(
            capture_failed(timed_out),
            case["rule"].text(),
            "{}",
            case["name"].text()
        );
    }
}

/// What the cases do not reach: one refusal refusing another, and rows of two
/// hosts, which may name the same pane.
#[test]
fn refusals_and_hosts() {
    let row = |id: &str, pane: &str| Row {
        id: id.to_owned(),
        pane: pane.to_owned(),
        ..Row::default()
    };
    let to = |pane: &str| Place {
        pane: pane.to_owned(),
        ..Place::default()
    };
    // a to b's pane, b to c's, and c stays: neither moves.
    let (a, b, c) = (row("a", "%1"), row("b", "%2"), row("c", "%3"));
    let places = BTreeMap::from([("a".to_owned(), to("%2")), ("b".to_owned(), to("%3"))]);
    assert!(moves(&[("h", &a), ("h", &b), ("h", &c)], &places).is_empty());
    let moved = moves(&[("h", &a), ("other", &b)], &places);
    assert_eq!(moved.len(), 2);
    // A row that was not found stays.
    let lost = BTreeMap::from([(
        "a".to_owned(),
        Place {
            rule: "pane.missing",
            ..Place::default()
        },
    )]);
    assert!(moves(&[("h", &a)], &lost).is_empty());
}
