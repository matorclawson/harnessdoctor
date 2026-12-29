//! `contracts/v1/collector/add-rows.json`.

mod json;

use harnessdoctor_census::discovery::Found;
use harnessdoctor_census::follow::Entry;
use harnessdoctor_census::places::Row;
use harnessdoctor_census::record::add_rows;
use json::Json;

fn entries(list: &Json) -> Vec<Entry> {
    list.list()
        .iter()
        .map(|r| Entry {
            row: Row {
                id: r["id"].text().into(),
                pane: r["pane"].text().into(),
                session: r["session"].text().into(),
                server: r["tmux"].text().into(),
                ..Row::default()
            },
            cli: r["cli"].text().into(),
            host: r["host"].text().into(),
        })
        .collect()
}

#[test]
fn add_rows_contract() {
    let path = format!(
        "{}/../../../contracts/v1/collector/add-rows.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let found = Found {
            keep: entries(&case["keep"]),
            stale: entries(&case["stale"]),
            ..Found::default()
        };
        let got = add_rows(case["inventory"].text().as_bytes(), &found);
        assert_eq!(got.is_err(), case["refused"].flag(), "{name}");
        let got = got.ok().flatten().map(|b| String::from_utf8(b).unwrap());
        let want = match &case["want"] {
            Json::Null => None,
            text => Some(text.text().to_owned()),
        };
        assert_eq!(got, want, "{name}");
    }
}
