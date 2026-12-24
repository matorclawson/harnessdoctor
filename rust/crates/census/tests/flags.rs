//! `contracts/v1/collector/flags.json`: heavy context and idle sessions with
//! open work. The Go program runs the same file.

mod json;

use harnessdoctor_census::flags::{flag, Flag, Limits, Session, State};
use harnessdoctor_census::mail::Mail;

const AT: i64 = 1_800_000_000;

#[test]
fn flags() {
    let path = format!(
        "{}/../../../contracts/v1/collector/flags.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let (state, read_as, read) = match case["state"].text() {
            "idle-ok" => (State::Idle, "idle-ok", "prompt.ready"),
            "working" => (State::Working, "working", "turn.progress"),
            other => panic!("{name}: {other}"),
        };
        let (idle_for, age) = (case["idleFor"].number(), case["mailAge"].number());
        let pending = case["pending"].number();
        let limits = Limits {
            stale: 1800,
            idle: case["idleSeconds"].number(),
            context_fraction: 0.85,
            context_tokens: case["contextTokens"].number(),
            mail: false,
        };
        let session = Session {
            state,
            tokens: case["tokens"].number(),
            window: case["window"].number(),
            mail: Some(Mail {
                unread: 0,
                pending,
                oldest: if pending > 0 { AT - age } else { 0 },
            }),
            activity: AT - idle_for,
        };
        let got = flag(&session, AT, &limits);
        assert_eq!(
            (
                got.map_or(read_as, Flag::state),
                got.map_or(read, Flag::rule)
            ),
            (case["expect"].text(), case["rule"].text()),
            "{name}"
        );
        if let Some(Flag::Owing { since }) = got {
            assert_eq!(since, AT - idle_for.min(age), "{name}");
        }
    }
}

/// What the cases, all with mail counts and a screen read, do not reach.
#[test]
fn without_counts_or_an_idle_screen() {
    let limits = Limits {
        stale: 1800,
        idle: 1,
        context_fraction: 0.85,
        context_tokens: 0,
        mail: true,
    };
    let waiting = Mail {
        unread: 0,
        pending: 1,
        oldest: 1,
    };
    let read = |state, tokens, mail| {
        let session = Session {
            state,
            tokens,
            window: 100,
            mail,
            activity: 1,
        };
        flag(&session, AT, &limits)
    };
    assert_eq!(read(State::Idle, 0, None), Some(Flag::MailUnavailable));
    // A full context is said before the silence of the mail service.
    assert_eq!(read(State::Idle, 85, None), Some(Flag::ContextFull));
    for state in [State::Working, State::Unknown] {
        assert_eq!(read(state, 0, Some(waiting)), None);
        assert_eq!(read(state, 0, None), None);
        assert_eq!(read(state, 85, Some(waiting)), Some(Flag::ContextFull));
    }
    // Counts whose sum is too large to hold are still mail that waits.
    let most = Mail {
        unread: 1,
        pending: i64::MAX,
        oldest: 1,
    };
    let unhurried = Limits { idle: 0, ..limits };
    let session = Session {
        state: State::Idle,
        tokens: 0,
        window: 0,
        mail: Some(most),
        activity: 1,
    };
    assert_eq!(flag(&session, AT, &unhurried), Some(Flag::Stale));
    let quiet = Limits {
        mail: false,
        ..limits
    };
    let session = Session {
        state: State::Idle,
        tokens: 0,
        window: 0,
        mail: None,
        activity: 1,
    };
    assert_eq!(flag(&session, AT, &quiet), None);
}
