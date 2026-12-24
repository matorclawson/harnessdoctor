//! What is flagged on a session that was read: mail it has not answered and a
//! context that is filling up. This is the port of those cases of `derive` in
//! `model.go`; `contracts/v1/collector/flags.json` and the states in `mail.json`
//! are what both must pass.
//!
//! It judges only a session whose screen was read as idle, at work or unknown: a
//! dialog, a stopped harness and the like are not for it. Looping, and work seen
//! from a changed screen, need the reading before, and give way to every flag
//! here.
//!
//! One difference from Go: it adds the pending and unread counts to see whether
//! any mail waits, and a sum too large to hold turns negative and reads as none.
//! Each count is looked at on its own here.

use crate::mail::Mail;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum State {
    Idle,
    Working,
    Unknown,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Flag {
    /// Idle past the limit while a pending message waits, `since` being when
    /// both had begun.
    Owing { since: i64 },
    /// Idle with mail waiting past the limit.
    Stale,
    /// The context fills the set share of its window.
    ContextFull,
    /// The context holds the set number of tokens.
    ContextTokens,
    /// Idle, and the mail service that is set up says nothing of the session.
    MailUnavailable,
}

impl Flag {
    pub fn state(self) -> &'static str {
        match self {
            Flag::Owing { .. } => "idle-owing",
            Flag::Stale => "stale",
            Flag::ContextFull | Flag::ContextTokens => "context-heavy",
            Flag::MailUnavailable => "unknown",
        }
    }

    pub fn rule(self) -> &'static str {
        match self {
            Flag::Owing { .. } => "idle.open-work",
            Flag::Stale => "mail.unanswered",
            Flag::ContextFull => "context.threshold",
            Flag::ContextTokens => "context.tokens",
            Flag::MailUnavailable => "mail.unavailable",
        }
    }
}

#[derive(Clone, Copy, Debug)]
pub struct Limits {
    /// Seconds mail may wait.
    pub stale: i64,
    /// Seconds a session may sit idle with mail pending; zero or less never flags
    /// it.
    pub idle: i64,
    /// The share of the window that is a full context.
    pub context_fraction: f64,
    /// Tokens that are a heavy context in any window; zero or less for none.
    pub context_tokens: i64,
    /// Whether any mail service is set up. Without one there is nothing to wait
    /// for.
    pub mail: bool,
}

#[derive(Clone, Copy, Debug)]
pub struct Session {
    pub state: State,
    /// Tokens in the context, and the window they fill; zero or less where
    /// unknown.
    pub tokens: i64,
    pub window: i64,
    /// What waits for it, or nothing where that is not known.
    pub mail: Option<Mail>,
    /// When it last put anything out, in Unix seconds; zero or less where
    /// unknown.
    pub activity: i64,
}

/// The flag on a session at `at`, the first that holds, or none.
pub fn flag(session: &Session, at: i64, limits: &Limits) -> Option<Flag> {
    let idle = session.state == State::Idle;
    // Differences wrap, as Go's do.
    if let Some(mail) = session.mail.filter(|_| idle) {
        let since = session.activity.max(mail.oldest);
        if limits.idle > 0
            && mail.pending > 0
            && session.activity > 0
            && mail.oldest > 0
            && at.wrapping_sub(since) >= limits.idle
        {
            return Some(Flag::Owing { since });
        }
        if (mail.pending > 0 || mail.unread > 0)
            && mail.oldest > 0
            && at.wrapping_sub(mail.oldest) >= limits.stale
        {
            return Some(Flag::Stale);
        }
    }
    if session.window > 0
        && session.tokens as f64 >= session.window as f64 * limits.context_fraction
    {
        return Some(Flag::ContextFull);
    }
    if limits.context_tokens > 0 && session.tokens >= limits.context_tokens {
        return Some(Flag::ContextTokens);
    }
    (idle && session.mail.is_none() && limits.mail).then_some(Flag::MailUnavailable)
}
