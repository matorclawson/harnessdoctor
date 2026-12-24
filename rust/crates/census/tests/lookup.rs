//! `contracts/v1/collector/lookup.json`: a transcript lookup that could not be
//! made. The Go program runs the same file.

mod json;

use std::time::{Duration, Instant};

use harnessdoctor_census::lookup::{Reading, Unlooked};
use json::Json;

fn reading(v: &Json) -> Reading {
    Reading {
        tokens: v["tokens"].number(),
        at: v["at"].number(),
        window: v["window"].number(),
    }
}

#[test]
fn lookups() {
    let path = format!(
        "{}/../../../contracts/v1/collector/lookup.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let made = match case["lookup"].text() {
            "none" => true,
            "unknown" | "no-table" => false,
            other => panic!("{name}: {other}"),
        };
        let prev = reading(&case["prev"]);
        let mut held = Unlooked::default();
        let base = Instant::now();
        held.start("a", made, None, prev, 0, base);
        let seconds = u64::try_from(case["unreadableFor"].number()).expect("seconds");
        let at = base + Duration::from_secs(seconds);
        let got = held.start("a", made, None, prev, 0, at);
        assert_eq!(got, reading(&case["want"]), "{name}");
    }
}

#[test]
fn a_made_lookup_starts_the_bound_afresh() {
    let prev = Reading {
        tokens: 900,
        at: 50,
        window: 0,
    };
    let mut held = Unlooked::default();
    let base = Instant::now();
    let at = |s: u64| base + Duration::from_secs(s);
    held.start("a", false, None, prev, 500, at(1000));
    held.start("a", true, None, prev, 500, at(1100));
    let got = held.start("a", false, None, prev, 500, at(1120));
    assert_eq!((got.tokens, got.window), (900, 500));
}

#[test]
fn a_reading_does_not_pass_to_another_session() {
    let prev = Reading {
        tokens: 900,
        at: 50,
        window: 1000,
    };
    let mut held = Unlooked::default();
    let base = Instant::now();
    let at = |s: u64| base + Duration::from_secs(s);
    held.start("a", true, Some("10@1"), prev, 0, at(1000));
    // The same session, and one that cannot be told, keep it.
    for session in [Some("10@1"), None] {
        assert_eq!(held.start("a", false, session, prev, 0, at(1001)), prev);
    }
    let got = held.start("a", false, Some("11@2"), prev, 500, at(1002));
    assert_eq!((got.tokens, got.at, got.window), (0, 0, 500));
}

#[test]
fn a_time_before_the_failure_began_drops_the_reading() {
    let prev = Reading {
        tokens: 900,
        at: 50,
        window: 1000,
    };
    let mut held = Unlooked::default();
    let base = Instant::now();
    held.start("a", false, None, prev, 0, base + Duration::from_secs(1000));
    let got = held.start("a", false, None, prev, 0, base);
    assert_eq!(got, Reading::default());
}
