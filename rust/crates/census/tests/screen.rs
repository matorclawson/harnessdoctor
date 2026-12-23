//! `contracts/v1/collector/screen-rules.json`: the shipped rules over screens.

mod json;

use harnessdoctor_census::screen::{classify, Rule};

fn read(path: &str) -> json::Json {
    let path = format!("{}/../../../{path}", env!("CARGO_MANIFEST_DIR"));
    json::parse(&std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}")))
}

fn shipped() -> Vec<Rule> {
    read("config/rules.json")["rules"]
        .list()
        .iter()
        .map(|r| {
            Rule::new(
                r["id"].text(),
                r["state"].text(),
                usize::try_from(r["lines"].number()).expect("lines"),
                r["pattern"].text(),
            )
            .unwrap_or_else(|e| panic!("{e}"))
        })
        .collect()
}

#[test]
fn screen_rules() {
    let rules = shipped();
    let cases = read("contracts/v1/collector/screen-rules.json");
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let (state, rule) = classify(&rules, case["screen"].text());
        assert_eq!(
            (state, rule),
            (case["want"]["state"].text(), case["want"]["rule"].text()),
            "{}",
            case["name"].text()
        );
    }
}

#[test]
fn a_pattern_it_cannot_read_is_an_error() {
    for pattern in [
        "\\w",
        "\\z",
        "[[:alpha:]]",
        "(?=a)",
        "(?P<n>a)",
        "(?U)a",
        "\\pL",
        "a**",
        "*a",
        "(a",
        "a)",
        "[a",
        "a{2,1}",
        "a{1001}",
        "a{x}",
        "[z-a]",
    ] {
        assert!(Rule::new("r", "s", 1, pattern).is_err(), "{pattern}");
    }
}
