//! `contracts/v1/collector/times.json`: activity and time in state. The Go
//! program runs the same file.

mod json;

use harnessdoctor_census::flags::Limits;
use harnessdoctor_census::times::{derive, Config, Holds, Reading};

const CONFIG: Config = Config {
    limits: Limits {
        stale: 0,
        idle: 0,
        context_fraction: 0.85,
        context_tokens: 0,
        mail: false,
    },
    loop_samples: 8,
};

#[test]
fn times() {
    let path = format!(
        "{}/../../../contracts/v1/collector/times.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let mut holds = Holds::default();
        let mut prev = Reading::default();
        for (i, step) in case["steps"].list().iter().enumerate() {
            let step = step.object();
            let number = |key| step.get(key).map_or(0, json::Json::number);
            let text = |key| step.get(key).map_or("", json::Json::text).to_owned();
            let flag = |key| step.get(key).is_some_and(json::Json::flag);
            if flag("restart") {
                holds = Holds::new(holds.held().clone());
            }
            let now = Reading {
                at: number("at"),
                state: text("state"),
                rule: text("rule"),
                hash: text("hash"),
                activity: number("activity"),
                usage_at: number("usageAt"),
                file: number("file").unsigned_abs(),
                turn_start: number("turnStart"),
                ..Reading::default()
            };
            let mut now = derive(&prev, now, &CONFIG);
            holds.settle("one", &prev, &mut now);
            let want = &step["want"];
            assert_eq!(
                (now.since, now.activity),
                (want["since"].number(), want["activity"].number()),
                "{name} step {i}"
            );
            if let Some(rule) = want.object().get("rule") {
                assert_eq!(now.rule, rule.text(), "{name} step {i}");
            }
            if !flag("lost") {
                holds.committed("one", &now);
                prev = now;
            }
        }
    }
}

/// What the cases, which compare times only, do not reach.
#[test]
fn loops_and_changed_screens() {
    let read = |state: &str, hash: &str, repeats| Reading {
        at: 100,
        state: state.to_owned(),
        hash: hash.to_owned(),
        repeats,
        ..Reading::default()
    };
    let config = Config {
        loop_samples: 3,
        ..CONFIG
    };
    let next = |prev: &Reading, now| {
        let got = derive(prev, now, &config);
        (got.state, got.rule, got.repeats)
    };
    let is = |state: &str, rule: &str, repeats| (state.to_owned(), rule.to_owned(), repeats);
    let prev = read("working", "a", 2);
    assert_eq!(
        next(&prev, read("working", "a", 0)),
        is("looping", "progress.unchanged", 3)
    );
    assert_eq!(next(&prev, read("working", "b", 0)), is("working", "", 0));
    assert_eq!(
        next(&prev, read("unknown", "b", 0)),
        is("working", "activity.changed", 0)
    );
    assert_eq!(next(&prev, read("unknown", "a", 0)), is("unknown", "", 0));
    // No screen, nothing to judge; and its fingerprint is kept.
    let blind = derive(&prev, read("unknown", "", 0), &config);
    assert_eq!(
        (blind.state.as_str(), blind.hash.as_str()),
        ("unknown", "a")
    );
}
