//! `contracts/v1/collector/agy.json`: what an `agy` process shows of itself. The
//! Go program runs the same file.

mod json;

use harnessdoctor_census::agy::{log, model, read, Stamp};

/// Days from 1970-01-01, for a clock with no zone: the cases compare a time
/// with the stamp it was worked out from, so the zone cancels.
fn unix(s: Stamp) -> i64 {
    let (y, m) = if s.month > 2 {
        (s.year, i64::from(s.month) - 3)
    } else {
        (s.year - 1, i64::from(s.month) + 9)
    };
    let days = 365 * y + y / 4 - y / 100 + y / 400 + (153 * m + 2) / 5 + i64::from(s.day) - 719_469;
    days * 86_400 + i64::from(s.hour * 3600 + s.minute * 60 + s.second)
}

fn stamp(month: u32, day: u32, hour: u32, minute: u32, second: u32) -> Stamp {
    Stamp {
        year: 2026,
        month,
        day,
        hour,
        minute,
        second,
    }
}

#[test]
fn agy_cases() {
    let path = format!(
        "{}/../../../contracts/v1/collector/agy.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    let (changed, noon) = (unix(stamp(12, 9, 23, 0, 0)), unix(stamp(12, 9, 12, 0, 0)));
    for case in cases.list() {
        let name = case["name"].text();
        let strings = |key: &str| {
            case[key]
                .list()
                .iter()
                .map(|a| a.text())
                .collect::<Vec<_>>()
        };
        match case["kind"].text() {
            "model" => assert_eq!(model(&strings("args")), case["want"].text(), "{name}"),
            "log" => {
                let got = log(&strings("files")).unwrap_or_default();
                let want = (case["wantHome"].text(), case["wantLog"].text());
                assert_eq!(got, want, "{name}");
            }
            kind @ ("account" | "quota") => {
                let got = read(case["log"].text().as_bytes(), 2026, changed, noon, unix);
                if kind == "account" {
                    assert_eq!(got.email, case["want"].text(), "{name}");
                    continue;
                }
                // "2026-12-09T22:41:02": the line the wait is counted from.
                let t = case["stamp"].text();
                let n = |at: usize| t[at..at + 2].parse().expect(name);
                let from = unix(stamp(n(5), n(8), n(11), n(14), n(17)));
                let after = if got.resets == 0 {
                    0
                } else {
                    got.resets - from
                };
                assert_eq!(after, case["wantAfterSeconds"].number(), "{name}");
            }
            other => panic!("{name}: kind {other}"),
        }
    }
}

#[test]
fn a_december_line_in_a_january_log_is_last_year() {
    let line = b"E1231 23:00:00.1 1 c.go:1] Individual quota reached. Resets in 2h\n";
    let changed = unix(Stamp {
        year: 2027,
        ..stamp(1, 1, 0, 30, 0)
    });
    let got = read(line, 2027, changed, changed, unix);
    assert_eq!(got.resets, unix(stamp(12, 31, 23, 0, 0)) + 7200);
}

#[test]
fn lines_that_cannot_be_read_say_nothing() {
    for line in [
        "E1309 22:00:00 Individual quota reached. Resets in 2h",
        "E1209 22:00:00 Individual quota reached. Resets in 99999999999999999999h",
        "E1209 22:00:00 Individual quota reached. Resets in soon",
        "no stamp: Individual quota reached. Resets in 2h",
    ] {
        assert_eq!(read(line.as_bytes(), 2026, 0, 0, unix).resets, 0, "{line}");
    }
}

#[test]
fn a_day_the_calendar_has_not_says_nothing() {
    let resets = |day: &str, year: i64, changed: i64| {
        let line = format!("E{day} 10:00:00.1 1 c.go:1] Individual quota reached. Resets in 2h\n");
        read(line.as_bytes(), year, changed, 0, unix).resets
    };
    let in_year = |year, month, day| {
        unix(Stamp {
            year,
            ..stamp(month, day, 0, 0, 0)
        })
    };
    for day in ["0230", "0431", "0229", "1301", "0100"] {
        assert_eq!(resets(day, 2026, in_year(2026, 12, 31)), 0, "{day}");
    }
    assert!(resets("0229", 2028, in_year(2028, 12, 31)) > 0);
    // In a January log it is last year's line: there is one after a leap year,
    // and none before the leap day of the year the log was written in.
    assert_eq!(
        resets("0229", 2025, in_year(2025, 1, 2)),
        in_year(2024, 2, 29) + 12 * 3600
    );
    assert_eq!(resets("0229", 2028, in_year(2028, 1, 2)), 0);
}

#[test]
fn a_wait_past_what_a_time_holds_leaves_the_last_one() {
    let log = b"E1209 10:00:00.1 1 c.go:1] Individual quota reached. Resets in 2h\n\
E1209 10:00:01.1 1 c.go:1] Individual quota reached. Resets in 2562047788015215h\n";
    let changed = unix(stamp(12, 9, 11, 0, 0));
    let got = read(log, 2026, changed, changed, unix);
    assert_eq!(got.resets, unix(stamp(12, 9, 12, 0, 0)));
}
