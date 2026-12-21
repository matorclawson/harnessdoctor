//! One tick of the observer for one seat, tier by tier, and the loop that runs
//! ticks. Read-only: it reads panes, git and logs, and writes only its own
//! output lines.

use std::time::Duration;

use crate::gate::{self, Gate, Tick};
use crate::state::{Action, Observation, State, Verdict};
use crate::tier2::{self, Truth};
use crate::{ollama, prompt, sha256, tier1};

/// The model, if one is asked.
#[derive(Clone, Debug)]
pub struct Model {
    pub url: String,
    pub model: String,
    pub timeout: Duration,
}

/// What is remembered of one seat between ticks.
#[derive(Default)]
pub struct Seat {
    gate: Gate,
    last_hash: String,
    turns: Vec<String>,
    writes: Vec<u32>,
    before: Truth,
    active_ticks: u32,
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
    pub log_flat: bool,
    pub now: i64,
    /// Tier 2 is due: every third tick.
    pub tier2_due: bool,
}

impl Seat {
    /// Takes one look and says what is seen.
    pub fn observe(&mut self, look: &Look, model: Option<&Model>) -> Observation {
        let tail: String = {
            let lines: Vec<&str> = look.screen.lines().collect();
            lines[lines.len().saturating_sub(60)..].join("\n")
        };
        let evidence =
            sha256::hex(format!("{tail}\n{}\n{}", look.truth.head, look.truth.diff).as_bytes());
        let screen_hash = sha256::hex(tail.as_bytes());
        let changed = screen_hash != self.last_hash;
        let active = changed || busy(look.screen);
        self.active_ticks = if active { self.active_ticks + 1 } else { 0 };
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

        if let Some(v) = tier1::reflex(look.screen, look.dead) {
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
            };
            decided = tier2::classify(&input);
            if self.active_ticks == 0 || look.truth != self.before {
                self.before = look.truth.clone();
            }
        }
        if let Some(v) = decided.clone() {
            return done(2, v);
        }
        if let Some(m) = model {
            let claim = gate::claims_completion(look.screen);
            let tick = Tick {
                now: look.now,
                screen_hash: &screen_hash,
                head: &look.truth.head,
                active,
                settled: false,
                unclear: active,
                claim,
            };
            if self.gate.ask(&tick) {
                let nonce = prompt::fresh_nonce();
                match ollama::ask(
                    &m.url,
                    &m.model,
                    &nonce,
                    look.seat,
                    look.screen,
                    &look.truth,
                    m.timeout,
                ) {
                    Ok(v) => return done(3, v),
                    Err(e) => eprintln!(
                        "hd-watch: the model was not asked or did not answer for {}: {e}",
                        look.seat
                    ),
                }
            }
        }
        done(
            2,
            if active {
                Verdict::new(State::Progressing, Action::None, "")
            } else {
                Verdict::new(State::IdleClean, Action::None, "no activity on the screen")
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
            log_flat: true,
            now,
            tier2_due,
        }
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
            None,
        );
        assert_eq!(
            (o.tier, o.verdict.state, o.verdict.action),
            (1, State::PromptStuck, Action::EscalateArchitect)
        );
        assert_eq!(o.evidence_hash.len(), 64);
    }

    #[test]
    fn a_changing_screen_is_progressing_and_a_still_one_idle() {
        let mut s = Seat::default();
        assert_eq!(
            s.observe(&look("compiling a", 10, false), None)
                .verdict
                .state,
            State::Progressing
        );
        assert_eq!(
            s.observe(&look("compiling b", 20, false), None)
                .verdict
                .state,
            State::Progressing
        );
        assert_eq!(
            s.observe(&look("compiling b", 30, false), None)
                .verdict
                .state,
            State::IdleClean
        );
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
            let o = s.observe(&look(t, 10 * (i as i64 + 1), true), None);
            if i == 2 {
                assert_eq!((o.tier, o.verdict.state), (2, State::ZombieSpin));
            }
        }
    }

    #[test]
    fn the_model_is_asked_of_an_unclear_turn_and_its_answer_is_tier_three() {
        use std::io::{Read, Write};
        let l = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let url = format!("http://{}", l.local_addr().unwrap());
        let body = r#"{"message":{"content":"{\"state\":\"BLOCKED_WAITING\",\"claim_matches_evidence\":false,\"blocker\":\"waits for review\",\"recommended_action\":\"WAIT\"}"}}"#;
        let h = std::thread::spawn(move || {
            let (mut c, _) = l.accept().unwrap();
            let mut buf = vec![0u8; 65536];
            let mut n = 0;
            while !String::from_utf8_lossy(&buf[..n]).contains("END_UNTRUSTED_SCREEN") {
                n += c.read(&mut buf[n..]).unwrap();
            }
            write!(
                c,
                "HTTP/1.1 200 OK\r\nContent-Length: {}\r\n\r\n{body}",
                body.len()
            )
            .unwrap();
        });
        let m = Model {
            url,
            model: "qwen3.8".into(),
            timeout: Duration::from_secs(5),
        };
        let mut s = Seat::default();
        let o = s.observe(
            &look("The work is done and merged.\nesc to interrupt", 100, false),
            Some(&m),
        );
        h.join().unwrap();
        assert_eq!(
            (o.tier, o.verdict.state, o.verdict.claim_matches_evidence),
            (3, State::BlockedWaiting, false)
        );
    }

    #[test]
    fn with_no_model_nothing_is_sent_anywhere() {
        let mut s = Seat::default();
        let o = s.observe(&look("The work is done and merged.", 100, false), None);
        assert_eq!(o.tier, 2);
    }
}
