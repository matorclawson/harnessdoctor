//! What a session is running: model, reasoning level and harness version,
//! read from transcript lines alone. This is the port of the pure parsing
//! path in `collect.go` / `facts.go`; the cases in `contracts/v1/collector/facts.json`
//! drive both.

use crate::usage::{parse_usage, Usage};

#[derive(Debug, Default, PartialEq)]
pub struct Facts {
    /// The model the latest turn names, `""` if unknown.
    pub model: String,
    /// The reasoning level, `""` if unknown.
    pub effort: String,
    /// The harness version, `""` if unknown.
    pub version: String,
    /// Unix time of the record naming the current model and effort.
    pub at: i64,
    /// Unix time when this unbroken run of model + effort began.
    pub since: i64,
    /// The run may have begun before `since`.
    pub open: bool,
}

pub(crate) fn effort_name(s: &str) -> &str {
    if !s.is_empty()
        && s.len() <= 16
        && s.as_bytes()[0].is_ascii_lowercase()
        && s.bytes()
            .all(|b| b.is_ascii_lowercase() || b == b'_' || b == b'-')
    {
        s
    } else {
        ""
    }
}

pub(crate) fn version_name(s: &str) -> &str {
    if !s.is_empty()
        && s.len() <= 32
        && s.as_bytes()[0].is_ascii_digit()
        && s.bytes()
            .all(|b| b.is_ascii_alphanumeric() || b".+-".contains(&b))
    {
        s
    } else {
        ""
    }
}

pub(crate) fn model_name(s: &str) -> &str {
    if !s.is_empty()
        && s.len() <= 64
        && s.as_bytes()[0].is_ascii_alphanumeric()
        && s.bytes()
            .all(|b| b.is_ascii_alphanumeric() || b"._:/[]-".contains(&b))
    {
        s
    } else {
        ""
    }
}

/// What a session is running, from its transcript lines.
///
/// `cli` is "Claude Code" or "Codex". `lines` are raw JSON lines from the
/// transcript. `held` is a model already noted by an earlier release that
/// recorded no time for it; pass `b""` when none.
pub fn session_facts(cli: &str, lines: &[&[u8]], held: &[u8]) -> Facts {
    let mut u = Usage {
        model: String::from_utf8_lossy(held).into_owned(),
        ..Usage::default()
    };
    let mut window = 0;
    for &line in lines {
        parse_usage(line, cli, &mut u, &mut window);
    }
    Facts {
        model: u.model,
        effort: u.effort,
        version: u.version,
        at: u.model_at,
        since: u.model_since,
        open: u.model_open,
    }
}
