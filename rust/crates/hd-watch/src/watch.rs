//! One tick of the observer for one seat, tier by tier, and the loop that runs
//! ticks. Read-only: it reads panes, git and logs, and writes only its own
//! output lines.

use std::time::Duration;

use crate::gate::{self, Gate, Tick};
use crate::slow::{Slow, Snapshot};
use crate::state::{Action, Observation, State, Verdict};
use crate::tier2::{self, Truth};
use crate::{sha256, tier1};

/// The model, if one is asked.
#[derive(Clone, Debug)]
pub struct Model {
    pub url: String,
    pub model: String,
    pub timeout: Duration,
    /// The Jev classifier, in place of the Ollama at `url`, when it is set.
    pub jev: Option<crate::jev::Jev>,
}

/// The seconds a seat is left alone by the model after it was asked about it.
pub use crate::gate::COOLDOWN;

/// What is remembered of one seat between ticks.
pub struct Seat {
    gate: Gate,
    last_hash: String,
    turns: Vec<String>,
    writes: Vec<u32>,
    before: Truth,
    active_ticks: u32,
    /// Looks in a row, at the reads of the sockets, that showed a closed connection held.
    dead_conn_reads: u32,
}

/// Write-tool calls on a screen, counted from the tool names the harnesses print.
pub fn count_writes(screen: &str) -> u32 {
    let s = screen.to_lowercase();
    [
        "write(",
        "edit(",
        "multiedit(",
        "apply_patch",
        "notebookedit(",
    ]
    .iter()
    .map(|w| s.matches(w).count() as u32)
    .sum()
}

/// Whether the screen shows the seat at work.
fn busy(screen: &str) -> bool {
    let s = screen.to_lowercase();
    s.contains("esc to interrupt") || s.contains("working (") || s.contains("thinking")
}

/// What one tick shows: the screen, the host's truth, and the time.
pub struct Look<'a> {
    pub seat: &'a str,
    pub screen: &'a str,
    pub dead: bool,
    pub truth: Truth,
    pub log_flat: Option<bool>,
    /// Closed sockets the seat's processes still hold, where that was read.
    pub dead_conns: Option<u32>,
    /// Nothing but a shell is at the pane's foreground.
    pub at_shell: bool,
    /// A coding-agent harness is at the foreground.
    pub at_harness: bool,
    /// What is at the foreground, for the record.
    pub command: &'a str,
    pub now: i64,
    /// Tier 2 is due: every third tick.
    pub tier2_due: bool,
}

impl Default for Seat {
    fn default() -> Seat {
        Seat::new(COOLDOWN)
    }
}

impl Seat {
    /// A seat that the model is asked about at most once in `cooldown` seconds.
    pub fn new(cooldown: i64) -> Seat {
        Seat {
            gate: Gate::new(cooldown),
            last_hash: String::new(),
            turns: Vec::new(),
            writes: Vec::new(),
            before: Truth::default(),
            active_ticks: 0,
            dead_conn_reads: 0,
        }
    }

    /// Takes one look and says what is seen. It never waits for the model: a
    /// snapshot goes to the slow lane, and an answer that has come back from an
    /// earlier look is what is reported, at tier 3.
    pub fn observe(&mut self, look: &Look, key: &str, slow: Option<&Slow>) -> Observation {
        let tail: String = {
            let lines: Vec<&str> = look.screen.lines().collect();
            lines[lines.len().saturating_sub(60)..].join("\n")
        };
        let (screen_hash, evidence) = sha256::hex_and_with(
            tail.as_bytes(),
            format!("\n{}\n{}", look.truth.head, look.truth.diff).as_bytes(),
        );
        let changed = screen_hash != self.last_hash;
        let active = changed || busy(look.screen);
        self.active_ticks = if active { self.active_ticks + 1 } else { 0 };
        // The sockets are read on the scheduled looks only, and every one of them is
        // recorded here, before any tier can decide and return: a held connection counts
        // when it is seen on read after read. A read that finds none, a seat that is not
        // looking active, and any look at all that finds the seat idle, start the count
        // over.
        if self.active_ticks == 0 {
            self.dead_conn_reads = 0;
        } else if look.tier2_due {
            self.dead_conn_reads = match look.dead_conns {
                Some(n) if n > 0 => self.dead_conn_reads + 1,
                _ => 0,
            };
        }
        if changed {
            self.turns.push(tail.clone());
            self.writes.push(count_writes(&tail));
            if self.turns.len() > 6 {
                self.turns.remove(0);
                self.writes.remove(0);
            }
        }
        self.last_hash = screen_hash.clone();
        let done = |tier: u8, verdict: Verdict| Observation {
            seat: look.seat.to_string(),
            at: look.now,
            tier,
            verdict,
            evidence_hash: evidence.clone(),
        };

        // An answer is taken at once, so that a decision at a lower tier cannot leave
        // it waiting to be attributed to a later look.
        let answer = slow.and_then(|s| s.take(key));
        if let Some(v) = tier1::reflex(look.screen, look.dead, look.at_harness) {
            return done(1, v);
        }
        let mut decided = None;
        if look.tier2_due {
            let input = tier2::Input {
                turns: &self.turns,
                writes: &self.writes,
                now: &look.truth,
                before: &self.before,
                active_ticks: self.active_ticks,
                log_flat: look.log_flat,
                dead_conns: look.dead_conns,
                dead_conn_reads: self.dead_conn_reads,
            };
            decided = tier2::classify(&input);
            if self.active_ticks == 0 || look.truth != self.before {
                self.before = look.truth.clone();
            }
        }
        if let Some(v) = decided.clone() {
            return done(2, v);
        }
        if let Some(slow) = slow {
            // An answer is reported with the evidence and the time it was asked
            // about, never with the present look's; one about another seat (the
            // pane was reused) is dropped.
            if let Some(a) = answer.filter(|a| a.seat == look.seat) {
                return Observation {
                    seat: a.seat,
                    at: a.at,
                    tier: 3,
                    verdict: a.verdict,
                    evidence_hash: a.evidence,
                };
            }
            let claim = gate::claims_completion(look.screen);
            let tick = Tick {
                now: look.now,
                screen_hash: &screen_hash,
                head: &look.truth.head,
                active,
                settled: false,
                // Unclear: something is going on, or something other than a shell
                // is at the foreground of a screen that has gone quiet.
                unclear: active || !look.at_shell,
                claim,
            };
            if self.gate.ask(&tick) {
                slow.submit(
                    key,
                    Snapshot {
                        seat: look.seat.to_string(),
                        screen: look.screen.to_string(),
                        truth: look.truth.clone(),
                        before: self.before.clone(),
                        evidence: evidence.clone(),
                        at: look.now,
                    },
                );
            }
        }
        done(
            2,
            if active {
                Verdict::new(State::Progressing, Action::None, "")
            } else if look.at_shell || look.at_harness {
                // A harness shows on its own screen when it is at work, so a quiet
                // one is at its prompt; a quiet shell has nothing running.
                Verdict::new(State::IdleClean, Action::None, "quiet screen at a prompt")
            } else {
                // Quiet, but a command is running: that is progress, not idleness
                // and not blocking, until something shows otherwise.
                Verdict::new(
                    State::Progressing,
                    Action::None,
                    &format!("quiet screen; {} is running", look.command),
                )
            },
        )
    }
}

/// Reads a duration like `10`, `10s`, `2m` or `1h` as seconds.
pub fn parse_duration(s: &str) -> Option<u64> {
    let (n, unit) = match s.char_indices().find(|(_, c)| !c.is_ascii_digit()) {
        Some((i, _)) => s.split_at(i),
        None => (s, "s"),
    };
    let n: u64 = n.parse().ok()?;
    match unit {
        "s" => Some(n),
        "m" => n.checked_mul(60),
        "h" => n.checked_mul(3600),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn look<'a>(screen: &'a str, now: i64, tier2_due: bool) -> Look<'a> {
        Look {
            seat: "alpha",
            screen,
            dead: false,
            truth: Truth::default(),
            log_flat: None,
            dead_conns: None,
            at_shell: true,
            at_harness: false,
            command: "zsh",
            now,
            tier2_due,
        }
    }

    #[test]
    fn a_connection_that_first_shows_on_the_sixth_tick_is_not_a_stalled_stream() {
        let busy = "working (12s) esc to interrupt";
        let truth = Truth {
            head: "a".into(),
            ..Truth::default()
        };
        let mut s = Seat::new(300);
        let at = |s: &mut Seat, tick: u32, conns: Option<u32>| {
            let mut l = look(busy, 100 + tick as i64 * 10, tick % 3 == 2);
            l.truth = truth.clone();
            l.dead_conns = conns;
            l.log_flat = Some(true);
            s.observe(&l, "%1", None)
        };
        // Ticks 0 to 4: nothing is held. On tick 5 (the sixth) a connection appears.
        for tick in 0..5 {
            let o = at(&mut s, tick, if tick % 3 == 2 { Some(0) } else { None });
            assert!(
                !o.verdict.blocker.contains("looks in a row"),
                "{}",
                o.verdict.blocker
            );
        }
        let sixth = at(&mut s, 5, Some(2));
        assert!(
            !sixth.verdict.blocker.contains("looks in a row"),
            "{}",
            sixth.verdict.blocker
        );
        // Seen again on the next two reads, it has been held for a minute.
        for tick in 6..8 {
            at(&mut s, tick, None);
        }
        let seventh = at(&mut s, 8, Some(2));
        assert!(
            !seventh.verdict.blocker.contains("looks in a row"),
            "{}",
            seventh.verdict.blocker
        );
        for tick in 9..11 {
            at(&mut s, tick, None);
        }
        let held = at(&mut s, 11, Some(2));
        assert!(
            held.verdict.blocker.contains("3 looks in a row"),
            "{}",
            held.verdict.blocker
        );
        // A read that finds none starts the count over.
        for tick in 12..14 {
            at(&mut s, tick, None);
        }
        let gone = at(&mut s, 14, Some(0));
        assert!(
            !gone.verdict.blocker.contains("looks in a row"),
            "{}",
            gone.verdict.blocker
        );
    }

    /// Looks of one seat that is busy and unchanged in git, with the sockets read on the
    /// scheduled ones. Returns what each look reported.
    fn run_looks(plan: &[(bool, bool, Option<u32>)]) -> Vec<String> {
        let truth = Truth {
            head: "a".into(),
            ..Truth::default()
        };
        let mut s = Seat::new(300);
        let mut out = Vec::new();
        for (tick, (idle, dead_pane, conns)) in plan.iter().enumerate() {
            let screen = if *idle {
                "ready"
            } else {
                "working (12s) esc to interrupt"
            };
            let mut l = look(screen, 100 + tick as i64 * 10, conns.is_some());
            l.truth = truth.clone();
            l.dead_conns = *conns;
            l.log_flat = Some(true);
            l.dead = *dead_pane;
            out.push(s.observe(&l, "%1", None).verdict.blocker);
        }
        out
    }

    #[test]
    fn a_look_a_lower_tier_decides_still_counts_as_a_read() {
        // Three scheduled reads with a connection held would call it; here the second
        // read finds none, but a dead pane (tier 1) decides that look. The count must
        // still start over, so the next positive read is only the first.
        let held = Some(2);
        let none = Some(0);
        let out = run_looks(&[
            (false, false, None),
            (false, false, None),
            (false, false, held),
            (false, false, None),
            (false, false, None),
            (false, false, held),
            (false, false, None),
            (false, false, None),
            (false, true, none), // tier 1 decides; the read still resets the count
            (false, false, None),
            (false, false, None),
            (false, false, held),
        ]);
        assert!(!out.last().unwrap().contains("looks in a row"), "{:?}", out);
    }

    #[test]
    fn a_stop_of_activity_between_reads_starts_the_count_over() {
        let held = Some(2);
        let out = run_looks(&[
            (false, false, None),
            (false, false, None),
            (false, false, held),
            (false, false, None),
            (false, false, None),
            (false, false, held),
            (true, false, None), // the seat is idle on an unscheduled look
            (true, false, None),
            (false, false, None),
            (false, false, None),
            (false, false, None),
            (false, false, None),
            (false, false, None),
            (false, false, None),
            (false, false, None),
            (false, false, held), // active again for long enough, but only one read since
        ]);
        assert!(!out.last().unwrap().contains("looks in a row"), "{:?}", out);
    }

    #[test]
    fn a_question_printed_by_a_shell_command_is_not_a_stalled_seat() {
        let screen = "$ ./migrate --check\nThis table has no index. Continue?\n$ ";
        // The pane's foreground is a bare shell.
        let mut s = Seat::new(300);
        let shell = s.observe(&look(screen, 100, false), "%1", None);
        assert_ne!(
            shell.verdict.state,
            State::PromptStuck,
            "{:?}",
            shell.verdict
        );
        // The same screen under a harness is a stalled question.
        let mut s = Seat::new(300);
        let mut l = look(screen, 100, false);
        l.at_shell = false;
        l.at_harness = true;
        let harness = s.observe(&l, "%1", None);
        assert_eq!(harness.verdict.state, State::PromptStuck);
        assert_eq!(harness.tier, 1);
    }

    #[test]
    fn durations() {
        assert_eq!(parse_duration("60s"), Some(60));
        assert_eq!(parse_duration("10"), Some(10));
        assert_eq!(parse_duration("2m"), Some(120));
        assert_eq!(parse_duration("1h"), Some(3600));
        assert_eq!(parse_duration("x"), None);
        assert_eq!(parse_duration("5d"), None);
        assert_eq!(parse_duration(""), None);
    }

    #[test]
    fn writes_are_counted_from_tool_names() {
        assert_eq!(count_writes("● Write(a.rs)\n● Edit(b.rs)\nRead(c)"), 2);
        assert_eq!(count_writes("nothing"), 0);
    }

    #[test]
    fn a_prompt_is_decided_at_tier_one() {
        let mut s = Seat::default();
        let o = s.observe(
            &look(
                "Do you trust? 1. Yes, I trust this folder 2. No, exit",
                10,
                false,
            ),
            "%1",
            None,
        );
        assert_eq!(
            (o.tier, o.verdict.state, o.verdict.action),
            (1, State::PromptStuck, Action::EscalateArchitect)
        );
        assert_eq!(o.evidence_hash.len(), 64);
    }

    #[test]
    fn a_changing_screen_is_progressing_and_a_still_one_at_a_shell_idle() {
        let mut s = Seat::default();
        assert_eq!(
            s.observe(&look("compiling a", 10, false), "%1", None)
                .verdict
                .state,
            State::Progressing
        );
        assert_eq!(
            s.observe(&look("compiling b", 20, false), "%1", None)
                .verdict
                .state,
            State::Progressing
        );
        assert_eq!(
            s.observe(&look("compiling b", 30, false), "%1", None)
                .verdict
                .state,
            State::IdleClean
        );
    }

    #[test]
    fn a_quiet_screen_with_a_command_running_is_not_idle() {
        let mut s = Seat::default();
        let mut l = look("cargo build", 10, false);
        l.at_shell = false;
        l.command = "cargo";
        s.observe(&l, "%1", None);
        l.now = 20;
        let o = s.observe(&l, "%1", None);
        assert_eq!(o.verdict.state, State::Progressing);
        assert!(o.verdict.blocker.contains("cargo"));
    }

    #[test]
    fn a_quiet_harness_is_at_its_prompt() {
        let mut s = Seat::default();
        let mut l = look("waiting for input", 10, false);
        l.at_shell = false;
        l.at_harness = true;
        l.command = "claude";
        s.observe(&l, "%1", None);
        l.now = 20;
        assert_eq!(s.observe(&l, "%1", None).verdict.state, State::IdleClean);
    }

    #[test]
    fn a_seat_that_repeats_itself_is_found_at_tier_two() {
        let mut s = Seat::default();
        for (i, t) in [
            "I will now check the build again and report",
            "I will now check the build again and report.",
            "I will now check the build again, and report",
        ]
        .iter()
        .enumerate()
        {
            let o = s.observe(&look(t, 10 * (i as i64 + 1), true), "%1", None);
            if i == 2 {
                assert_eq!((o.tier, o.verdict.state), (2, State::ZombieSpin));
            }
        }
    }

    #[test]
    fn the_model_never_holds_up_a_look_and_its_answer_comes_at_tier_three_later() {
        use std::sync::Arc;
        use std::time::Instant;
        let slow = Slow::start_with(Arc::new(|_| {
            std::thread::sleep(Duration::from_millis(300));
            Ok(Verdict {
                state: State::BlockedWaiting,
                action: Action::Wait,
                claim_matches_evidence: false,
                blocker: "waits for review".into(),
            })
        }));
        let mut s = Seat::new(60);
        let t = Instant::now();
        let first = s.observe(
            &look("The work is done and merged.\nesc to interrupt", 100, false),
            "%1",
            Some(&slow),
        );
        assert!(
            t.elapsed() < Duration::from_millis(100),
            "a look waited for the model: {:?}",
            t.elapsed()
        );
        assert_eq!(first.tier, 2);
        let end = Instant::now() + Duration::from_secs(5);
        let o = loop {
            let o = s.observe(
                &look("The work is done and merged.\nesc to interrupt", 110, false),
                "%1",
                Some(&slow),
            );
            if o.tier == 3 || Instant::now() > end {
                break o;
            }
            std::thread::sleep(Duration::from_millis(20));
        };
        assert_eq!(
            (o.tier, o.verdict.state, o.verdict.claim_matches_evidence),
            (3, State::BlockedWaiting, false)
        );
    }

    #[test]
    fn an_answer_keeps_the_evidence_and_time_it_was_asked_about() {
        use std::sync::Arc;
        use std::time::Instant;
        let slow = Slow::start_with(Arc::new(|_| {
            Ok(Verdict::new(State::BlockedWaiting, Action::Wait, "old"))
        }));
        let mut s = Seat::new(60);
        let asked = "The work is done and merged.\nesc to interrupt";
        let first = s.observe(&look(asked, 100, false), "%1", Some(&slow));
        let changed = "The work is done and merged.\nesc to interrupt\nmore";
        let end = Instant::now() + Duration::from_secs(5);
        let o = loop {
            // The screen has changed since the model was asked.
            let o = s.observe(&look(changed, 110, false), "%1", Some(&slow));
            if o.tier == 3 || Instant::now() > end {
                break o;
            }
            std::thread::sleep(Duration::from_millis(20));
        };
        assert_eq!(o.tier, 3);
        assert_eq!(o.at, 100, "the time of the snapshot, not of the look");
        assert_eq!(o.evidence_hash, first.evidence_hash, "the asked evidence");
    }

    #[test]
    fn an_answer_about_another_seat_in_a_reused_pane_is_dropped() {
        use std::sync::Arc;
        use std::time::Instant;
        let slow = Slow::start_with(Arc::new(|_| {
            Ok(Verdict::new(State::BlockedWaiting, Action::Wait, "old"))
        }));
        let screen = "The work is done and merged.\nesc to interrupt";
        let mut a = Seat::new(60);
        a.observe(&look(screen, 100, false), "%1", Some(&slow));
        // Let the answer land.
        let end = Instant::now() + Duration::from_secs(5);
        while slow.backlog().0 > 0 && Instant::now() < end {
            std::thread::sleep(Duration::from_millis(10));
        }
        std::thread::sleep(Duration::from_millis(150));
        // The pane now holds another seat.
        let mut b = Seat::new(60);
        let mut l = look(screen, 120, false);
        l.seat = "beta";
        let o = b.observe(&l, "%1", Some(&slow));
        assert_ne!(o.tier, 3, "an answer about alpha was reported for beta");
        assert_eq!(o.seat, "beta");
    }

    #[test]
    fn with_no_model_nothing_is_sent_anywhere() {
        let mut s = Seat::default();
        let o = s.observe(
            &look("The work is done and merged.", 100, false),
            "%1",
            None,
        );
        assert_eq!(o.tier, 2);
    }

    #[test]
    fn the_fast_loop_over_a_hundred_screens_is_fast() {
        let screens: Vec<String> = (0..100)
            .map(|i| {
                (0..60)
                    .map(|l| format!("line {l} of seat {i}: compiling crate number {}\n", l * i))
                    .collect()
            })
            .collect();
        let mut seats: Vec<Seat> = (0..100).map(|_| Seat::default()).collect();
        // Wake the core before timing. After tests that mostly sleep, macOS can
        // leave this thread running several times slower than the same loop alone.
        let warm = std::time::Instant::now();
        while warm.elapsed() < Duration::from_millis(200) {
            std::hint::spin_loop();
        }
        let t = std::time::Instant::now();
        for round in 0..3 {
            for (i, seat) in seats.iter_mut().enumerate() {
                let mut l = look(&screens[i], 10 + round, round == 2);
                l.log_flat = Some(false);
                seat.observe(&l, &format!("%{i}"), None);
            }
        }
        let per_round = t.elapsed() / 3;
        eprintln!("100-screen average per round {per_round:?}");
        // The rule is 5 ms a round in a release build; a debug build is held to a
        // looser bound, so that this fails on a slow loop and not on a slow compiler.
        let limit = if cfg!(debug_assertions) {
            Duration::from_millis(250)
        } else {
            Duration::from_millis(5)
        };
        assert!(per_round < limit, "{per_round:?} for a hundred screens");
    }
}
