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

const OLD: Reading = Reading {
    tokens: 900,
    at: 50,
    window: 1000,
};

fn shown(r: Reading) -> (i64, i64, i64) {
    (r.tokens, r.at, r.window)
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
        let base = Instant::now();
        let seconds = u64::try_from(case["unreadableFor"].number()).expect("seconds");
        let mut held = Unlooked::default();
        held.found("a", None, reading(&case["prev"]));
        let got = match case["lookup"].text() {
            "none" => {
                held.found("a", None, Reading::default());
                Reading::default()
            }
            "unknown" | "no-table" => {
                held.missed("a", None, 0, base);
                held.missed("a", None, 0, base + Duration::from_secs(seconds))
            }
            other => panic!("{name}: {other}"),
        };
        assert_eq!(got, reading(&case["want"]), "{name}");
    }
}

#[test]
fn a_made_lookup_starts_the_bound_afresh() {
    let mut held = Unlooked::default();
    let base = Instant::now();
    let at = |s: u64| base + Duration::from_secs(s);
    held.found("a", None, OLD);
    held.missed("a", None, 500, at(1000));
    held.found("a", None, OLD);
    assert_eq!(shown(held.missed("a", None, 500, at(1120))), shown(OLD));
}

#[test]
fn a_dropped_reading_does_not_return() {
    let base = Instant::now();
    let at = |s: u64| base + Duration::from_secs(s);
    // Another session, the bound, and a time before the first failure.
    for (session, later) in [
        (Some("11@2"), at(1001)),
        (Some("10@1"), at(1120)),
        (Some("10@1"), base),
    ] {
        let mut held = Unlooked::default();
        held.found("a", Some("10@1"), OLD);
        for same in [Some("10@1"), None] {
            assert_eq!(held.missed("a", same, 0, at(1000)), OLD);
        }
        for (session, now) in [(session, later), (session, at(1002)), (None, at(1003))] {
            assert_eq!(shown(held.missed("a", session, 500, now)), (0, 0, 500));
        }
    }
}
