//! What a row of an `agy` seat shows after a sweep, as `readAgy` fills it.

use harnessdoctor_census::agy::{fill, Read, Shown, Turn};
use harnessdoctor_census::usage::Usage;

fn before() -> Shown {
    Shown {
        started: 5,
        usage: Usage {
            model: "old".into(),
            tokens: 10,
            at: 50,
            model_at: 50,
            file: 1,
            offset: 100,
            ..Usage::default()
        },
        email: "a@example.test".into(),
        resets: 2000,
        window: 500_000,
    }
}

fn turn(offset: i64, at: i64) -> Turn {
    Turn {
        model: "new".into(),
        effort: "high".into(),
        tokens: 20,
        at,
        file: 1,
        offset,
    }
}

#[test]
fn an_unreadable_log_keeps_what_the_same_process_showed() {
    let row = fill(&before(), 5, "args", None, None, 1000, true);
    assert_eq!(row, before());
    assert_eq!(fill(&before(), 5, "args", None, None, 2000, true).resets, 0);
    assert_eq!(
        fill(&before(), 5, "args", None, None, 1000, false).email,
        ""
    );
}

#[test]
fn a_restarted_process_inherits_nothing() {
    let row = fill(&before(), 9, "args", None, None, 1000, true);
    assert_eq!((row.started, row.resets, row.email.as_str()), (9, 0, ""));
    assert_eq!((row.usage.model.as_str(), row.usage.tokens), ("args", 0));
    // A start that was not known is not known to differ.
    let unknown = Shown {
        started: 0,
        ..before()
    };
    assert_eq!(
        fill(&unknown, 9, "args", None, None, 1000, true).usage,
        before().usage
    );
}

#[test]
fn a_sweep_that_learns_no_start_does_not_forget_the_process() {
    let unseen = fill(&before(), 0, "args", None, None, 1000, true);
    assert_eq!((unseen.started, &unseen.usage), (5, &before().usage));
    // Its account and quota are not shown for a process not known to be theirs.
    assert_eq!((unseen.email.as_str(), unseen.resets), ("", 0));
    let back = fill(&unseen, 5, "args", None, None, 1000, true);
    assert_eq!(back.usage, before().usage);
    let other = fill(&unseen, 9, "args", None, None, 1000, true);
    assert_eq!(
        (other.usage.model.as_str(), other.usage.tokens),
        ("args", 0)
    );
}

#[test]
fn what_is_read_without_a_start_is_not_credited_to_the_last_process() {
    let read = Read {
        email: "b@example.test".into(),
        resets: 3000,
    };
    let reply = turn(200, 60);
    let unseen = fill(&before(), 0, "args", Some(&reply), Some(&read), 1000, true);
    assert_eq!(unseen.usage, before().usage);
    assert_eq!((unseen.email.as_str(), unseen.resets), ("", 0));
    let back = fill(&unseen, 5, "args", None, None, 1000, true);
    assert_eq!(back.usage, before().usage);
    assert_eq!((back.email.as_str(), back.resets), ("", 0));
    let other = fill(&unseen, 9, "args", None, None, 1000, true);
    assert_eq!(
        (other.usage.model.as_str(), other.usage.tokens),
        ("args", 0)
    );
}

#[test]
fn what_is_read_before_any_start_is_known_is_not_kept() {
    let reply = turn(200, 60);
    let unseen = fill(&Shown::default(), 0, "args", Some(&reply), None, 1000, true);
    let empty = Shown {
        window: 500_000,
        ..Shown::default()
    };
    assert_eq!(unseen, empty);
    let known = fill(&unseen, 9, "args", None, None, 1000, true);
    assert_eq!(
        (known.usage.model.as_str(), known.usage.tokens),
        ("args", 0)
    );
}

#[test]
fn only_a_reply_not_read_before_counts() {
    let again = fill(&before(), 5, "args", Some(&turn(100, 60)), None, 1000, true);
    assert_eq!(again.usage, before().usage);
    let new = fill(&before(), 5, "args", Some(&turn(200, 50)), None, 1000, true);
    assert_eq!((new.usage.model.as_str(), new.usage.tokens), ("new", 20));
    assert_eq!((new.usage.effort.as_str(), new.usage.offset), ("high", 200));
    // An older reply counts its context and leaves the later model.
    let older = fill(&before(), 5, "args", Some(&turn(200, 40)), None, 1000, true);
    assert_eq!(
        (older.usage.model.as_str(), older.usage.tokens),
        ("old", 20)
    );
}

#[test]
fn a_log_that_was_read_replaces_the_account_and_quota() {
    let read = Read {
        email: "b@example.test".into(),
        resets: 0,
    };
    let row = fill(&before(), 5, "args", None, Some(&read), 1000, true);
    assert_eq!((row.email.as_str(), row.resets), ("b@example.test", 0));
}

#[test]
fn a_window_set_by_hand_outranks_the_ceiling() {
    let row = fill(&Shown::default(), 5, "args", None, None, 1000, true);
    assert_eq!(row.window, 500_000);
    let set = Shown {
        window: 200_000,
        ..before()
    };
    assert_eq!(
        fill(&set, 9, "args", None, None, 1000, true).window,
        200_000
    );
}
