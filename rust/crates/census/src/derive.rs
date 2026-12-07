//! What a row's state, rule, activity and repeats are once its screen and
//! transcript have been read: the port of `derive` in `model.go`. The cases are
//! `contracts/v1/collector/derivation.json`. Arithmetic wraps as Go's does.

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Mail {
    pub unread: i64,
    pub pending: i64,
    pub oldest: i64,
}

/// The fields of a row that `derive` reads or sets.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Seat {
    pub at: i64,
    pub state: String,
    pub rule: String,
    pub hash: String,
    pub activity: i64,
    pub since: i64,
    pub repeats: i64,
    pub window: i64,
    pub tokens: i64,
    pub usage_at: i64,
    pub mail: Option<Mail>,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Config {
    pub stale_seconds: i64,
    pub loop_samples: i64,
    pub context_tokens: i64,
    pub idle_seconds: i64,
    pub context_fraction: f64,
    /// A mail service is configured, by URL or by seat.
    pub mail_configured: bool,
}

/// Since when a session has been idle with its oldest pending message waiting:
/// the later of the two, or 0 if either is unknown.
fn owing(s: &Seat) -> i64 {
    match &s.mail {
        Some(m) if s.activity > 0 && m.oldest > 0 => s.activity.max(m.oldest),
        _ => 0,
    }
}

fn set(s: &mut Seat, state: &str, rule: &str) {
    s.state = state.to_string();
    s.rule = rule.to_string();
}

pub fn derive(prev: &Seat, mut s: Seat, c: &Config) -> Seat {
    if s.activity > 0 {
        // tmux's own time of the last output, or the transcript's if later.
        s.activity = s.activity.max(s.usage_at.min(s.at));
    } else if prev.at == 0 {
        // A first look says nothing about when the session was last busy.
        s.activity = s.usage_at.min(s.at);
    } else if !s.hash.is_empty() && !prev.hash.is_empty() && s.hash != prev.hash
        || s.usage_at > prev.usage_at
    {
        s.activity = s.at;
    } else {
        s.activity = prev.activity;
    }
    if s.state == "working" && s.hash == prev.hash && s.usage_at == prev.usage_at {
        s.repeats = prev.repeats.wrapping_add(1);
    }
    if matches!(s.state.as_str(), "idle-ok" | "working" | "unknown") && !s.hash.is_empty() {
        let full = s.window > 0 && s.tokens as f64 >= s.window as f64 * c.context_fraction;
        let owed = owing(&s);
        let waiting = s
            .mail
            .as_ref()
            .map_or(0, |m| m.pending.wrapping_add(m.unread));
        let oldest = s.mail.as_ref().map_or(0, |m| m.oldest);
        let pending = s.mail.as_ref().map_or(0, |m| m.pending);
        if s.state == "idle-ok"
            && c.idle_seconds > 0
            && pending > 0
            && owed > 0
            && s.at.wrapping_sub(owed) >= c.idle_seconds
        {
            set(&mut s, "idle-owing", "idle.open-work");
        } else if s.state == "idle-ok"
            && waiting > 0
            && oldest > 0
            && s.at.wrapping_sub(oldest) >= c.stale_seconds
        {
            set(&mut s, "stale", "mail.unanswered");
        } else if full {
            set(&mut s, "context-heavy", "context.threshold");
        } else if c.context_tokens > 0 && s.tokens >= c.context_tokens {
            set(&mut s, "context-heavy", "context.tokens");
        } else if s.state == "working" && s.repeats >= c.loop_samples {
            set(&mut s, "looping", "progress.unchanged");
        } else if s.state == "unknown"
            && !prev.hash.is_empty()
            && (prev.hash != s.hash || s.usage_at > prev.usage_at)
        {
            set(&mut s, "working", "activity.changed");
        } else if s.state == "idle-ok" && s.mail.is_none() && c.mail_configured {
            // Without a message service there are no messages to wait for. Idle
            // is only in doubt when a configured service does not answer.
            set(&mut s, "unknown", "mail.unavailable");
        }
    }
    s.since = prev.since;
    if s.state != prev.state || s.since == 0 {
        s.since = s.at;
        // An idle session seen for the first time has been idle since its last
        // output.
        if prev.since == 0 && s.state == "idle-ok" && s.activity > 0 {
            s.since = s.activity;
        }
        // How long it has owed is the point of this one, and what an alert
        // counts from.
        if s.state == "idle-owing" {
            s.since = owing(&s);
        }
    }
    // Keep the last fingerprint through a sweep that read no screen, so that the
    // next read is compared with it and not counted as activity.
    if s.hash.is_empty() {
        s.hash = prev.hash.clone();
    }
    s
}
