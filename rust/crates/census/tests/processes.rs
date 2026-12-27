//! `contracts/v1/collector/process-facts.json`. The Go program runs the same file.

mod json;

use std::collections::BTreeMap;

use harnessdoctor_census::processes::{open_files, starts};
use json::Json;

fn object(value: &Json) -> &BTreeMap<String, Json> {
    match value {
        Json::Object(members) => members,
        other => panic!("not an object: {other:?}"),
    }
}

#[test]
fn process_fact_cases() {
    let path = format!(
        "{}/../../../contracts/v1/collector/process-facts.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases["starts"].list().is_empty() && !cases["open"].list().is_empty());
    for case in cases["starts"].list() {
        let got = starts(case["listing"].text().as_bytes());
        let want = object(&case["want"]);
        assert_eq!(got.len(), want.len(), "{}", case["name"].text());
        for (pid, began) in got {
            let want = &want[&pid.to_string()];
            assert_eq!(*want, Json::Number(began), "{}", case["name"].text());
        }
    }
    for case in cases["open"].list() {
        let got = open_files(case["listing"].text().as_bytes());
        let want = object(&case["want"]);
        assert_eq!(got.len(), want.len(), "{}", case["name"].text());
        for (pid, paths) in got {
            let want: Vec<Vec<u8>> = want[&pid.to_string()]
                .list()
                .iter()
                .map(Json::bytes)
                .collect();
            assert_eq!(paths, want, "{}", case["name"].text());
        }
    }
}
