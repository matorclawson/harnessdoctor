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

#[test]
fn folding_and_size_are_go_s_or_refused() {
    let matches = |pattern: &str, screen: &str| {
        let rule = Rule::new("r", "s", 0, pattern).unwrap_or_else(|e| panic!("{pattern}: {e}"));
        classify(&[rule], screen).1 == "r"
    };
    // What Go folds an ASCII letter to.
    for (pattern, screen) in [
        ("(?i)k", "\u{212a}"),
        ("(?i)[a-z]", "\u{17f}"),
        ("(?i)S", "\u{17f}"),
        ("(?i)you’ve ⚠", "YOU’VE ⚠"),
        ("(a{100}){10}", &"a".repeat(1000)),
    ] {
        assert!(matches(pattern, screen), "{pattern}");
    }
    assert!(!matches("(?i)[^s]", "\u{17f}"));
    let deep = "(".repeat(100_000);
    for pattern in [
        "(?i)é",
        "(?i)\u{212a}",
        "(?i)\u{17f}",
        "(?i)[à-ö]",
        "(?i)[^é]",
        "(a{1000}){1000}",
        "((a{10}){10}){11}",
        "(a{100,}){11}",
        "((((a{1000}){1000}){1000}){1000}){1000}",
        &"a{1000}".repeat(20),
        &deep,
    ] {
        assert!(Rule::new("r", "s", 1, pattern).is_err(), "{pattern:.40}");
    }
}
