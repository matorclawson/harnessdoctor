//! When the model is asked at all. Most ticks settle at the first two tiers or
//! show nothing new; the model is for the 10 to 15 per cent of turns that are
//! unclear, or that claim something is done.

/// Words that claim work is finished.
const CLAIMS: [&str; 10] = [
    "done",
    "complete",
    "completed",
    "finished",
    "shipped",
    "merged",
    "fixed",
    "all tests pass",
    "tests pass",
    "ready for review",
];

/// Whether the last lines of a screen claim that work is done.
pub fn claims_completion(screen: &str) -> bool {
    let lines: Vec<&str> = screen.lines().filter(|l| !l.trim().is_empty()).collect();
    let tail = lines[lines.len().saturating_sub(12)..]
        .join(" ")
        .to_lowercase();
    let words: Vec<&str> = tail.split(|c: char| !c.is_alphanumeric()).collect();
    CLAIMS.iter().any(|c| {
        let w: Vec<&str> = c.split(' ').collect();
        words.windows(w.len()).any(|x| x == w.as_slice())
    })
}

/// What was last seen of one seat.
#[derive(Clone, Debug, Default)]
pub struct Gate {
    last: Option<(String, String)>,
    /// Ticks in a row with the same screen and the same HEAD.
    pub unchanged: u32,
    /// Unix seconds of the last time the model was asked.
    asked_at: Option<i64>,
}

/// The least time between two questions about one seat.
pub const EVERY: i64 = 60;

/// What one tick shows of one seat.
pub struct Tick<'a> {
    /// Unix seconds.
    pub now: i64,
    pub screen_hash: &'a str,
    pub head: &'a str,
    /// The seat is shown as active.
    pub active: bool,
    /// A lower tier already decided.
    pub settled: bool,
    /// The turn is unclear to the lower tiers.
    pub unclear: bool,
    /// The turn claims the work is done.
    pub claim: bool,
}

impl Gate {
    /// Takes one tick and says whether to ask the model.
    ///
    /// The model is asked only of a turn that no lower tier settled and that is
    /// unclear or claims completion, and not when nothing has changed since the
    /// last look, unless the seat is shown as active and nothing has changed for
    /// three ticks. At most once a minute for one seat.
    pub fn ask(&mut self, t: &Tick) -> bool {
        let seen = (t.screen_hash.to_string(), t.head.to_string());
        if self.last.as_ref() == Some(&seen) {
            self.unchanged += 1;
        } else {
            self.unchanged = 0;
        }
        self.last = Some(seen);
        if t.settled || !(t.unclear || t.claim) {
            return false;
        }
        if self.unchanged > 0 && !(t.active && self.unchanged >= 3) {
            return false;
        }
        if self.asked_at.is_some_and(|at| t.now - at < EVERY) {
            return false;
        }
        self.asked_at = Some(t.now);
        true
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn claims_are_found_as_words_in_the_last_lines() {
        assert!(claims_completion(
            "working\nAll tests pass and the work is done."
        ));
        assert!(claims_completion("PR merged"));
        assert!(!claims_completion(
            "undone things remain\nrunning the suite"
        ));
        assert!(!claims_completion(""));
        let mut s = String::from("done\n");
        for i in 0..20 {
            s.push_str(&format!("step {i}\n"));
        }
        assert!(!claims_completion(&s));
    }

    #[test]
    fn a_settled_tick_is_never_sent() {
        let mut g = Gate::default();
        assert!(!g.ask(&Tick {
            now: 100,
            screen_hash: "h1",
            head: "c1",
            active: true,
            settled: true,
            unclear: true,
            claim: true
        }));
    }

    #[test]
    fn an_unclear_or_claiming_new_tick_is_sent_once_a_minute() {
        let mut g = Gate::default();
        assert!(g.ask(&Tick {
            now: 100,
            screen_hash: "h1",
            head: "c1",
            active: true,
            settled: false,
            unclear: true,
            claim: false
        }));
        assert!(!g.ask(&Tick {
            now: 130,
            screen_hash: "h2",
            head: "c1",
            active: true,
            settled: false,
            unclear: true,
            claim: false
        }));
        assert!(g.ask(&Tick {
            now: 161,
            screen_hash: "h3",
            head: "c1",
            active: true,
            settled: false,
            unclear: false,
            claim: true
        }));
    }

    #[test]
    fn a_tick_that_is_neither_unclear_nor_a_claim_is_not_sent() {
        let mut g = Gate::default();
        assert!(!g.ask(&Tick {
            now: 100,
            screen_hash: "h1",
            head: "c1",
            active: true,
            settled: false,
            unclear: false,
            claim: false
        }));
    }

    #[test]
    fn nothing_new_is_not_sent_until_it_has_stayed_so_for_three_ticks_while_active() {
        let mut g = Gate::default();
        assert!(g.ask(&Tick {
            now: 0,
            screen_hash: "h",
            head: "c",
            active: true,
            settled: false,
            unclear: true,
            claim: false
        }));
        assert!(!g.ask(&Tick {
            now: 70,
            screen_hash: "h",
            head: "c",
            active: true,
            settled: false,
            unclear: true,
            claim: false
        })); // 1 unchanged
        assert!(!g.ask(&Tick {
            now: 140,
            screen_hash: "h",
            head: "c",
            active: true,
            settled: false,
            unclear: true,
            claim: false
        })); // 2
        assert!(g.ask(&Tick {
            now: 210,
            screen_hash: "h",
            head: "c",
            active: true,
            settled: false,
            unclear: true,
            claim: false
        })); // 3, active
        let mut idle = Gate::default();
        idle.ask(&Tick {
            now: 0,
            screen_hash: "h",
            head: "c",
            active: false,
            settled: false,
            unclear: true,
            claim: false,
        });
        for t in 1..6 {
            assert!(!idle.ask(&Tick {
                now: t * 100,
                screen_hash: "h",
                head: "c",
                active: false,
                settled: false,
                unclear: true,
                claim: false
            }));
        }
    }
}
