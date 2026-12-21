//! What a session is running: model, reasoning level and harness version,
//! read from transcript lines alone. This is the port of the pure parsing
//! path in `collect.go` / `facts.go`; the cases in `contracts/v1/collector/facts.json`
//! drive both.

use crate::parse::{self, Val};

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

struct Accum {
    model: String,
    effort: String,
    version: String,
    model_at: i64,
    model_since: i64,
    model_open: bool,
}

impl Accum {
    fn new(held: &[u8]) -> Self {
        Accum {
            model: String::from_utf8_lossy(held).into_owned(),
            effort: String::new(),
            version: String::new(),
            model_at: 0,
            model_since: 0,
            model_open: false,
        }
    }

    /// Records that a transcript record at `at` names this model and effort.
    fn ran(&mut self, model: &str, effort: &str, at: i64) {
        if self.model_at == 0 {
            // First record. A held model from a prior release has no timestamp.
            self.model_open = self.model_open || !self.model.is_empty();
            self.model_since = at;
        } else if self.model != model || self.effort != effort {
            self.model_open = false;
            self.model_since = at;
        }
        self.model = model.to_string();
        self.effort = effort.to_string();
        self.model_at = at;
    }

    fn into_facts(self) -> Facts {
        Facts {
            model: self.model,
            effort: self.effort,
            version: self.version,
            at: self.model_at,
            since: self.model_since,
            open: self.model_open,
        }
    }
}

fn effort_name(s: &str) -> &str {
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

fn version_name(s: &str) -> &str {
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

fn model_name(s: &str) -> &str {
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
    let mut acc = Accum::new(held);
    for &line in lines {
        let Some(Val::Obj(_)) = parse::parse(line) else {
            continue;
        };
        let v = parse::parse(line).unwrap();
        let typ = v.get("type").str();
        let Some(at) = parse::rfc3339_unix(v.get("timestamp").str()) else {
            continue;
        };
        match cli {
            "Claude Code" => {
                if typ != "assistant" {
                    continue;
                }
                if v.get("isSidechain").bool() {
                    continue;
                }
                let msg = v.get("message");
                if msg.is_null() || msg.get("usage").is_null() {
                    continue;
                }
                let raw_model = msg.get("model").str();
                if raw_model == "<synthetic>" {
                    continue;
                }
                let model = model_name(raw_model);
                if !model.is_empty() {
                    let effort = effort_name(v.get("effort").str());
                    acc.ran(model, effort, at);
                    let ver = version_name(v.get("version").str());
                    if !ver.is_empty() {
                        acc.version = ver.to_string();
                    }
                }
            }
            "Codex" => match typ {
                "session_meta" => {
                    let ver = version_name(v.get("payload").get("cli_version").str());
                    if !ver.is_empty() {
                        acc.version = ver.to_string();
                    }
                }
                "turn_context" => {
                    let payload = v.get("payload");
                    let model = model_name(payload.get("model").str());
                    if !model.is_empty() {
                        let effort = effort_name(payload.get("effort").str());
                        acc.ran(model, effort, at);
                    }
                }
                "event_msg" => {
                    let payload = v.get("payload");
                    if payload.get("type").str() == "thread_settings_applied" {
                        let set = payload.get("thread_settings");
                        let model = model_name(set.get("model").str());
                        if !model.is_empty() {
                            let effort = effort_name(set.get("reasoning_effort").str());
                            acc.ran(model, effort, at);
                        }
                    }
                }
                _ => {}
            },
            _ => {}
        }
    }
    acc.into_facts()
}
