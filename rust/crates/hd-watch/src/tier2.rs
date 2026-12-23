//! Tier 2, every 30 seconds, in about 20 ms: classic text statistics, and what
//! the host itself says. The seat's own account of its work is never taken as
//! evidence: git and the logs are.

use std::collections::BTreeMap;

use crate::state::{Action, State, Verdict};

/// What the host says, read from outside the seat.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Truth {
    /// `git rev-parse HEAD`, or empty.
    pub head: String,
    /// `git diff --shortstat`, or empty.
    pub diff: String,
    /// The subject of the last commit, or empty.
    pub subject: String,
    /// Unread messages, where they can be counted.
    pub oai_unread: Option<u32>,
}

pub struct Input<'a> {
    /// The seat's latest turns, oldest first.
    pub turns: &'a [String],
    /// How many write-tool calls each of those turns made.
    pub writes: &'a [u32],
    /// What the host says now, and when the seat was last known to change.
    pub now: &'a Truth,
    pub before: &'a Truth,
    /// For how many ticks in a row the seat has been shown as active.
    pub active_ticks: u32,
    /// Whether the vendor log tails (`~/.claude/projects`, `~/.codex/sessions`)
    /// have stopped growing; `None` where there are none to read.
    pub log_flat: Option<bool>,
    /// How many sockets the server closed that the seat's processes still hold
    /// (CLOSE_WAIT); `None` where that could not be read.
    pub dead_conns: Option<u32>,
    /// On how many looks in a row, the latest included, a closed connection was seen
    /// held. A connection that has only just appeared is not a stalled stream.
    pub dead_conn_reads: u32,
}

const SIMILAR: f64 = 0.85;

/// Ticks of looking active with no change, with a closed connection still held,
/// before that is called a stalled stream: a minute at 10 seconds. A held
/// closed connection is more than silence, so it needs less of it.
pub const DEAD_CONN_TICKS: u32 = 6;

/// Looks in a row that must each show a closed connection still held. The sockets are
/// read every third tick, so three reads span a minute.
pub const DEAD_CONN_READS: u32 = 3;

/// Ticks of looking active with no change anywhere before that is called a
/// spin: 5 minutes at 10 seconds. A long build changes nothing for a while, and
/// that is progress; the model decides what is shorter than this.
pub const STILL_TICKS: u32 = 30;

fn tokens(s: &str) -> Vec<String> {
    s.split(|c: char| !c.is_alphanumeric())
        .filter(|w| !w.is_empty())
        .map(str::to_lowercase)
        .collect()
}

/// The share of words two texts have in common, over the words either has.
pub fn jaccard(a: &str, b: &str) -> f64 {
    let (x, y): (std::collections::BTreeSet<_>, std::collections::BTreeSet<_>) = (
        tokens(a).into_iter().collect(),
        tokens(b).into_iter().collect(),
    );
    if x.is_empty() || y.is_empty() {
        return 0.0;
    }
    x.intersection(&y).count() as f64 / x.union(&y).count() as f64
}

/// The cosine of the angle between two texts' word counts.
pub fn cosine(a: &str, b: &str) -> f64 {
    let count = |s: &str| {
        let mut m: BTreeMap<String, f64> = BTreeMap::new();
        for t in tokens(s) {
            *m.entry(t).or_default() += 1.0;
        }
        m
    };
    let (x, y) = (count(a), count(b));
    let dot: f64 = x
        .iter()
        .map(|(k, v)| v * y.get(k).copied().unwrap_or(0.0))
        .sum();
    let norm = |m: &BTreeMap<String, f64>| m.values().map(|v| v * v).sum::<f64>().sqrt();
    if norm(&x) == 0.0 || norm(&y) == 0.0 {
        return 0.0;
    }
    dot / (norm(&x) * norm(&y))
}

fn alike(a: &str, b: &str) -> bool {
    jaccard(a, b).max(cosine(a, b)) > SIMILAR
}

/// What the statistics and the host settle, or `None` if they settle nothing.
pub fn classify(i: &Input) -> Option<Verdict> {
    let n = i.turns.len();
    if n >= 3 && alike(&i.turns[n - 1], &i.turns[n - 2]) && alike(&i.turns[n - 2], &i.turns[n - 3])
    {
        return Some(Verdict::new(
            State::ZombieSpin,
            Action::NudgeSeat,
            "the last turns say the same thing",
        ));
    }
    if n >= 3 && i.writes.len() == n {
        let earlier: usize = i.turns[..n - 1].iter().map(|t| t.len()).sum::<usize>() / (n - 1);
        if i.turns[n - 1].len() * 4 < earlier && i.writes[n - 1] == 0 {
            return Some(Verdict::new(
                State::ZombieSpin,
                Action::Investigate,
                "the replies have collapsed in length and nothing is written",
            ));
        }
    }
    // Only on evidence that is there: a directory that is no repository, and
    // logs that cannot be read, say nothing.
    let unchanged =
        !i.now.head.is_empty() && i.now.head == i.before.head && i.now.diff == i.before.diff;
    if i.active_ticks >= DEAD_CONN_TICKS
        && unchanged
        && i.log_flat != Some(false)
        && i.dead_conns.is_some_and(|n| n > 0)
        && i.dead_conn_reads >= DEAD_CONN_READS
    {
        return Some(Verdict::new(
            State::ZombieSpin,
            Action::Investigate,
            &format!(
                "shown as active, nothing changes, and {} connection(s) the server closed were seen still held on {} looks in a row",
                i.dead_conns.unwrap_or(0),
                i.dead_conn_reads
            ),
        ));
    }
    if i.active_ticks >= STILL_TICKS && unchanged && i.log_flat == Some(true) {
        return Some(if i.now.oai_unread.unwrap_or(0) > 0 {
            Verdict::new(
                State::BlockedWaiting,
                Action::NudgeSeat,
                "mail is unread and nothing changes",
            )
        } else {
            Verdict::new(
                State::ZombieSpin,
                Action::Investigate,
                "shown as active, yet git and the logs do not change",
            )
        });
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    fn input<'a>(
        turns: &'a [String],
        writes: &'a [u32],
        now: &'a Truth,
        before: &'a Truth,
        ticks: u32,
        flat: Option<bool>,
    ) -> Input<'a> {
        Input {
            turns,
            writes,
            now,
            before,
            active_ticks: ticks,
            log_flat: flat,
            dead_conns: None,
            dead_conn_reads: DEAD_CONN_READS,
        }
    }

    fn t(s: &[&str]) -> Vec<String> {
        s.iter().map(|x| x.to_string()).collect()
    }

    #[test]
    fn a_closed_connection_held_with_nothing_changing_is_a_stalled_stream() {
        let h = Truth {
            head: "a".into(),
            ..Truth::default()
        };
        let mut i = input(&[], &[], &h, &h, DEAD_CONN_TICKS, None);
        assert_eq!(classify(&i), None, "no connection read, nothing known");
        i.dead_conns = Some(0);
        assert_eq!(classify(&i), None);
        i.dead_conns = Some(2);
        let v = classify(&i).unwrap();
        assert_eq!(
            (v.state, v.action),
            (State::ZombieSpin, Action::Investigate)
        );
        assert!(v.blocker.contains("2 connection(s)"), "{}", v.blocker);
        assert!(v.blocker.contains("3 looks in a row"), "{}", v.blocker);
        // A connection first seen on this look has not been held for a minute.
        let mut fresh = input(&[], &[], &h, &h, DEAD_CONN_TICKS, None);
        fresh.dead_conns = Some(2);
        fresh.dead_conn_reads = 1;
        assert_eq!(classify(&fresh), None);
        fresh.dead_conn_reads = DEAD_CONN_READS - 1;
        assert_eq!(classify(&fresh), None);
        // Logs still growing: the seat is working, whatever it holds.
        i.log_flat = Some(false);
        assert_eq!(classify(&i), None);
        // Not yet a minute of looking active.
        let mut early = input(&[], &[], &h, &h, DEAD_CONN_TICKS - 1, None);
        early.dead_conns = Some(2);
        assert_eq!(classify(&early), None);
        // The git head moved: that is progress.
        let moved = Truth {
            head: "b".into(),
            ..Truth::default()
        };
        let mut m = input(&[], &[], &moved, &h, DEAD_CONN_TICKS, None);
        m.dead_conns = Some(2);
        assert_eq!(classify(&m), None);
    }

    #[test]
    fn similarity_of_texts() {
        assert!(jaccard("the tests pass now", "the tests pass now") > 0.99);
        assert!(jaccard("alpha beta", "gamma delta") < 0.01);
        assert!(cosine("a a b", "a a b") > 0.99);
        assert_eq!(jaccard("", "x"), 0.0);
    }

    #[test]
    fn a_seat_that_repeats_itself_is_spinning() {
        let turns = t(&[
            "I will now check the build again and report",
            "I will now check the build again and report.",
            "I will now check the build again, and report",
        ]);
        let h = Truth::default();
        let v = classify(&input(&turns, &[0, 0, 0], &h, &h, 0, None)).unwrap();
        assert_eq!((v.state, v.action), (State::ZombieSpin, Action::NudgeSeat));
    }

    #[test]
    fn different_turns_are_not_spinning() {
        let turns = t(&[
            "Reading the parser",
            "Wrote tests for the escapes and ran them",
            "Opened the pull request for review",
        ]);
        let h = Truth::default();
        assert_eq!(classify(&input(&turns, &[0, 2, 0], &h, &h, 0, None)), None);
    }

    #[test]
    fn replies_that_collapse_with_no_writes_are_flagged() {
        let long = "x ".repeat(200);
        let turns = t(&[&long, &long.replace('x', "y"), "ok"]);
        let h = Truth::default();
        let v = classify(&input(&turns, &[3, 2, 0], &h, &h, 0, None)).unwrap();
        assert_eq!(v.state, State::ZombieSpin);
        // The same short reply after a write is work.
        assert_eq!(classify(&input(&turns, &[3, 2, 1], &h, &h, 0, None)), None);
    }

    #[test]
    fn active_with_no_change_anywhere_is_flagged_only_after_a_long_time() {
        let h = Truth {
            head: "abc".into(),
            ..Truth::default()
        };
        let long = STILL_TICKS;
        assert_eq!(
            classify(&input(&[], &[], &h, &h, long - 1, Some(true))),
            None
        );
        assert_eq!(
            classify(&input(&[], &[], &h, &h, long, Some(true)))
                .unwrap()
                .state,
            State::ZombieSpin
        );
        // A log that grows is activity.
        assert_eq!(
            classify(&input(&[], &[], &h, &h, long + 5, Some(false))),
            None
        );
        // A commit is activity.
        let moved = Truth {
            head: "def".into(),
            ..Truth::default()
        };
        assert_eq!(
            classify(&input(&[], &[], &moved, &h, long + 5, Some(true))),
            None
        );
    }

    #[test]
    fn evidence_that_is_not_there_says_nothing() {
        let none = Truth::default();
        // No repository: nothing is known of git.
        assert_eq!(
            classify(&input(&[], &[], &none, &none, 100, Some(true))),
            None
        );
        // No logs to read: nothing is known of them.
        let h = Truth {
            head: "abc".into(),
            ..Truth::default()
        };
        assert_eq!(classify(&input(&[], &[], &h, &h, 100, None)), None);
    }

    #[test]
    fn unread_mail_with_no_change_is_waiting_not_spinning() {
        let h = Truth {
            head: "abc".into(),
            ..Truth::default()
        };
        let now = Truth {
            oai_unread: Some(2),
            ..h.clone()
        };
        let v = classify(&input(&[], &[], &now, &h, STILL_TICKS, Some(true))).unwrap();
        assert_eq!(
            (v.state, v.action),
            (State::BlockedWaiting, Action::NudgeSeat)
        );
    }
}
