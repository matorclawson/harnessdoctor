//! `contracts/v1/collector/mail.json`: mail counts, and the state they give an
//! idle seat. The Go program runs the same file.

mod json;

use std::time::{Duration, UNIX_EPOCH};

use harnessdoctor_census::flags::{flag, Flag, Limits, Session, State};
use harnessdoctor_census::mail::parse;

#[test]
fn mail_counts() {
    let path = format!(
        "{}/../../../contracts/v1/collector/mail.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let got = parse(case["answer"].text().as_bytes());
        assert_eq!(got.is_none(), case["rejected"].flag(), "{name}");
        let Some(got) = got else { continue };
        let seats = case["seats"].object();
        assert_eq!(got.mailboxes.len(), seats.len(), "{name}");
        for (seat, want) in seats {
            let mail = got.mailboxes[seat];
            assert_eq!(
                (mail.unread, mail.pending, mail.oldest),
                (
                    want["Unread"].number(),
                    want["Pending"].number(),
                    want["Oldest"].number()
                ),
                "{name}: {seat}"
            );
        }
        let limits = Limits {
            stale: case["stale"].number(),
            idle: 0,
            context_fraction: 1.0,
            context_tokens: 0,
            mail: true,
        };
        for (seat, want) in case["want"].object() {
            let session = Session {
                state: State::Idle,
                tokens: 0,
                window: 0,
                mail: got.mailboxes.get(seat).copied(),
                activity: 0,
            };
            let state = flag(&session, case["at"].number(), &limits).map(Flag::state);
            assert_eq!(state.unwrap_or("idle-ok"), want.text(), "{name}: {seat}");
        }
    }
}

#[test]
fn the_time_of_an_answer_keeps_its_fraction() {
    for (time, seconds, nanos) in [
        ("2026-01-01T00:00:00.900Z", 1_767_225_600, 900_000_000),
        ("2026-01-01T00:00:00,0000000019Z", 1_767_225_600, 1),
        ("2026-01-01T01:00:00+01:00", 1_767_225_600, 0),
    ] {
        let answer = format!(r#"{{"at":"{time}","mailboxes":[]}}"#);
        let got = parse(answer.as_bytes()).expect(time).at;
        assert_eq!(got, UNIX_EPOCH + Duration::new(seconds, nanos), "{time}");
    }
    // Before 1970 the fraction still counts forward.
    let got = parse(br#"{"at":"1969-12-31T23:59:59.25Z","mailboxes":[]}"#).expect("1969");
    assert_eq!(got.at, UNIX_EPOCH - Duration::from_millis(750));
}
