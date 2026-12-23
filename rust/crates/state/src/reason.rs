//! Why an idle session is idle, from the end of its last reply. The reason is
//! a closed code with at most a request number, a seat name the caller knows
//! and a time of day: no words of the reply are kept, so none can leave.

/// How many of the last sentences are read: what a reply ends on is current.
const LAST: usize = 6;

/// In the order one outranks another where a reply gives several.
#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub enum Code {
    BlockedRuling,
    BlockedOperator,
    WaitingSeat,
    WaitingReview,
    WaitingMerge,
    WaitingHost,
    DoneReady,
}

const CODES: [(Code, &str, &[&str]); 7] = [
    (
        Code::BlockedRuling,
        "blocked_ruling",
        &[
            "ruling needed",
            "needs a ruling",
            "need a ruling",
            "waiting on a ruling",
            "one decision",
            "your decision",
        ],
    ),
    (
        Code::BlockedOperator,
        "blocked_operator",
        &[
            "operator needs to",
            "needs the operator",
            "waiting on the operator",
            "waiting for the operator",
            "operator run",
            "operator rehearsal",
            "needs you to",
        ],
    ),
    (Code::WaitingSeat, "waiting_seat", &[]),
    (
        Code::WaitingReview,
        "waiting_review",
        &[
            "waiting on review",
            "waiting for review",
            "waiting on re-review",
            "waiting for re-review",
            "awaiting review",
            "waiting on pair",
            "waiting on the verdict",
            "waiting for a verdict",
            "waiting on both reviewers",
        ],
    ),
    (
        Code::WaitingMerge,
        "waiting_merge",
        &[
            "waiting on merge",
            "waiting to merge",
            "waiting for the merge",
            "waiting on the council",
            "waiting on approval",
            "council/approve",
        ],
    ),
    (
        Code::WaitingHost,
        "waiting_host",
        &[
            "host lock",
            "host-lock",
            "waiting for the host",
            "waiting for a build slot",
            "load is below",
        ],
    ),
    (
        Code::DoneReady,
        "done_ready",
        &[
            "nothing to do",
            "no assigned work left",
            "all merged",
            "queue clear",
        ],
    ),
];

impl Code {
    pub fn name(self) -> &'static str {
        CODES[self as usize].1
    }

    pub fn from_name(name: &str) -> Option<Code> {
        CODES.iter().find(|c| c.1 == name).map(|c| c.0)
    }

    /// Whether a person is needed: these go to the attention queue.
    pub fn needs_attention(self) -> bool {
        matches!(self, Code::BlockedRuling | Code::BlockedOperator)
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Reason {
    pub code: Code,
    /// A request number of the sentence that gave the code.
    pub request: Option<u32>,
    /// A seat of `seats`, never text of the reply's own.
    pub seat: Option<String>,
    /// Hours and minutes, UTC.
    pub until: Option<(u8, u8)>,
}

impl Reason {
    pub fn label(&self) -> String {
        match self.code {
            Code::BlockedRuling => "Blocked · needs ruling".into(),
            Code::BlockedOperator => "Blocked · operator".into(),
            Code::WaitingSeat => format!("Waiting · {}", self.seat.as_deref().unwrap_or("seat")),
            Code::WaitingReview => "Waiting · review".into(),
            Code::WaitingMerge => "Waiting · merge".into(),
            Code::WaitingHost => "Waiting · host or lock".into(),
            Code::DoneReady => "Done · ready for next task".into(),
        }
    }

    /// The one line shown, made of the fields above and fixed words only.
    pub fn summary(&self) -> String {
        let mut line = self.label();
        if let Some(n) = self.request {
            line.push_str(&format!(" (#{n})"));
        }
        if let Some((h, m)) = self.until {
            line.push_str(&format!(" until {h:02}:{m:02}Z"));
        }
        line
    }
}

/// The reason the last reply gives, or `None`. `seats` are the names on the board.
pub fn read(reply: &str, seats: &[&str]) -> Option<Reason> {
    let sentences = sentences(reply);
    let last = &sentences[sentences.len().saturating_sub(LAST)..];
    let mut waits: Vec<Reason> = Vec::new();
    let mut done: Option<Reason> = None;
    let mut unclear = false;
    // A sentence can report one thing as over and another as current, so each of
    // its clauses is read by itself.
    let last: Vec<String> = last.iter().map(|s| s.to_lowercase()).collect();
    for l in last.iter().flat_map(|s| clauses(s)) {
        // A sentence that says something is over, or denies it, ends the waits
        // it speaks of and no others. One that only says "it" may mean any.
        if over(l) {
            let before = waits.len();
            waits.retain(|w| !speaks_of(l, w));
            if before == waits.len() && before > 0 {
                unclear |= ["it ", "that ", "this "].iter().any(|p| l.starts_with(p));
            }
            if l.contains("not ") || l.contains("no longer") {
                done = None;
            }
            continue;
        }
        let waited = seats.iter().find(|s| waits_for(l, &s.to_lowercase()));
        let found = CODES.iter().find(|(code, _, phrases)| match code {
            Code::WaitingSeat => waited.is_some(),
            _ => phrases.iter().any(|p| has(l, p)),
        });
        let Some(&(code, _, _)) = found else {
            continue;
        };
        let reason = Reason {
            code,
            request: request(l),
            seat: waited
                .filter(|_| code == Code::WaitingSeat)
                .map(|s| s.to_string()),
            until: until(l),
        };
        if code == Code::DoneReady {
            done = Some(reason);
        } else {
            done = None;
            waits.push(reason);
        }
    }
    // Done after a wait that nothing says is over: the reply does not tell which holds.
    if unclear || done.is_some() && !waits.is_empty() {
        return None;
    }
    // By rank; of two of one rank, the later.
    waits.into_iter().rev().min_by_key(|r| r.code).or(done)
}

fn clauses(sentence: &str) -> impl Iterator<Item = &str> {
    sentence
        .split(", ")
        .flat_map(|c| c.split(" and "))
        .flat_map(|c| c.split(" but "))
        .flat_map(|c| c.split(" so "))
        .map(str::trim)
}

/// Sentences of the reply's own words: code blocks, quotations, quoted and
/// backquoted spans and hook or command notices are left out.
fn sentences(reply: &str) -> Vec<String> {
    let mut out = Vec::new();
    let mut fenced = false;
    for line in reply.lines() {
        let line = line.replace('’', "'");
        let l = line.trim();
        if l.starts_with("```") {
            fenced = !fenced;
            continue;
        }
        let noise = ["hook failed", "hook error", "Update installed", "/model"];
        if fenced || l.starts_with('>') || noise.iter().any(|n| l.contains(n)) {
            continue;
        }
        let mut plain = String::new();
        let mut quote = None;
        for c in l.chars() {
            match (quote, c) {
                (None, '`' | '"') => quote = Some(c),
                (None, '“') => quote = Some('”'),
                (None, _) => plain.push(c),
                (Some(q), c) if c == q => quote = None,
                _ => {}
            }
        }
        // A mark ends a sentence where a space or the line's end follows: not
        // inside a name or a number.
        let mut from = 0;
        for (i, c) in plain.char_indices() {
            let end = i + c.len_utf8();
            let ends = matches!(c, '.' | '!' | '?' | ';')
                && plain[end..].chars().next().is_none_or(char::is_whitespace);
            if ends || end == plain.len() {
                let s = plain[from..end].trim();
                if !s.is_empty() {
                    out.push(s.to_string());
                }
                from = end;
            }
        }
    }
    out
}

/// Whether a sentence is about what a wait waits for: the same request, or else
/// the same kind of thing.
fn speaks_of(l: &str, wait: &Reason) -> bool {
    if let (Some(a), Some(b)) = (request(l), wait.request) {
        return a == b;
    }
    let words: &[&str] = match wait.code {
        Code::BlockedRuling => &["ruling", "decision"],
        Code::BlockedOperator => &["operator", "rehearsal"],
        Code::WaitingSeat => {
            return wait
                .seat
                .as_deref()
                .is_some_and(|s| l.contains(&s.to_lowercase()))
        }
        Code::WaitingReview => &["review", "verdict"],
        Code::WaitingMerge => &["merge", "council"],
        Code::WaitingHost => &["host", "lock", "slot"],
        Code::DoneReady => &[],
    };
    words.iter().any(|w| l.contains(w))
}

/// Whether the sentence speaks of a wait that is past or denied.
fn over(l: &str) -> bool {
    let denied = [
        "was waiting",
        "were waiting",
        "was blocked",
        "had been",
        "no longer",
        "not waiting",
        "not blocked",
        "not all merged",
        "not needed",
        "not required",
    ];
    if denied.iter().any(|p| has(l, p)) {
        return true;
    }
    let done = [
        "resolved",
        "completed",
        "came in",
        "has landed",
        "was approved",
        "is approved",
        "was merged",
        "has merged",
    ];
    // Said of what has not happened, or may, the same words end nothing.
    let not_yet = [
        "not", "still", "yet", "never", "unless", "until", "once", "when", "before", "after", "if",
        "to be",
    ];
    done.iter().any(|p| has(l, p)) && !l.contains("n't") && !not_yet.iter().any(|p| has(l, p))
}

/// `words` in `l` as whole words: "resolved" is not in "unresolved".
fn has(l: &str, words: &str) -> bool {
    l.match_indices(words).any(|(i, _)| {
        !l[..i].ends_with(char::is_alphanumeric)
            && !l[i + words.len()..].starts_with(char::is_alphanumeric)
    })
}

fn waits_for(l: &str, seat: &str) -> bool {
    !seat.is_empty()
        && ["waiting on ", "waiting for "].iter().any(|w| {
            l.match_indices(w).any(|(i, _)| {
                l[i + w.len()..].strip_prefix(seat).is_some_and(|rest| {
                    // A dot or an underscore with more after it is the name going on.
                    let after = rest.strip_prefix(['.', '_']).unwrap_or(rest);
                    !rest.starts_with(|c: char| c.is_alphanumeric() || c == '-')
                        && (after.len() == rest.len() || !after.starts_with(char::is_alphanumeric))
                })
            })
        })
}

/// The request a clause names, where it names one and no other.
fn request(l: &str) -> Option<u32> {
    let mut found = l.match_indices('#').filter_map(|(i, _)| {
        let digits: String = l[i + 1..]
            .chars()
            .take_while(char::is_ascii_digit)
            .collect();
        (1..=6)
            .contains(&digits.len())
            .then(|| digits.parse().ok())
            .flatten()
    });
    let first = found.next()?;
    found.all(|n| n == first).then_some(first)
}

/// "until 19:33Z".
fn until(l: &str) -> Option<(u8, u8)> {
    let at = l.find("until ")? + "until ".len();
    let t = l.get(at..at + 6)?.as_bytes();
    let two = |a: u8, b: u8| {
        (a.is_ascii_digit() && b.is_ascii_digit()).then(|| (a - b'0') * 10 + (b - b'0'))
    };
    if t[2] != b':' || t[5] != b'z' {
        return None;
    }
    let (h, m) = (two(t[0], t[1])?, two(t[3], t[4])?);
    (h < 24 && m < 60).then_some((h, m))
}
