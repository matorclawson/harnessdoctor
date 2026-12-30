//! What a session's transcript lines say of its context and its turns: the
//! tokens in use and the window they fill, the time a turn took, and the
//! model, reasoning level and harness version (`facts.rs`). Port of
//! `parseUsage` in `collect.go`; reading the files around it is not ported.

use crate::facts::{effort_name, model_name, version_name};
use crate::parse::{self, Kind, Val, View};

/// What the lines read so far say.
#[derive(Debug, Default, Clone, PartialEq)]
pub struct Usage {
    pub tokens: i64,
    pub at: i64,
    pub latency: i64,
    pub turn_start: i64,
    pub model: String,
    pub effort: String,
    pub version: String,
    pub model_at: i64,
    pub model_since: i64,
    pub model_open: bool,
    /// Where a reading of the file stopped, and which file (its inode) it was.
    pub offset: i64,
    pub file: u64,
}

/// The `turn_start` of a transcript read from its beginning that records no
/// turn. Any other value, zero included, does not say that.
pub const NO_TURN: i64 = -1;

impl Usage {
    /// Gives up saying that a transcript records no turn.
    pub(crate) fn may_have_turned(&mut self) {
        if self.turn_start == NO_TURN {
            self.turn_start = 0;
        }
    }

    /// Records that a record at a time names the model and reasoning level of a
    /// turn: `model_since` is when the unbroken run of that pair began, as far as
    /// this reading saw, and `model_open` says it may have begun before.
    pub fn ran(&mut self, model: &str, effort: &str, at: i64) {
        if self.model_at == 0 {
            // The first record read. A model already held came from a release
            // that did not note when.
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
}

/// A context window of a model Claude Code names in a transcript, which records
/// none itself. A model not listed has none shown.
fn claude_window(model: &str) -> i64 {
    // A date such as -20251001 ends an id: `-20[0-9]{6}$`.
    let b = model.as_bytes();
    let base = if b.len() >= 9
        && b[b.len() - 9] == b'-'
        && b[b.len() - 8] == b'2'
        && b[b.len() - 7] == b'0'
        && b[b.len() - 6..].iter().all(u8::is_ascii_digit)
    {
        &model[..model.len() - 9]
    } else {
        model
    };
    match base {
        "claude-fable-5-2" | "claude-fable-5-1" | "claude-fable-5" | "claude-mythos-5-2"
        | "claude-mythos-5-1" | "claude-opus-5-5" | "claude-opus-5" | "claude-opus-4-8"
        | "claude-opus-4-7" | "claude-opus-4-6" | "claude-sonnet-5-5" | "claude-sonnet-5"
        | "claude-sonnet-4-6" | "claude-haiku-5-5" => 1_000_000,
        "claude-haiku-4-5" => 200_000,
        _ => 0,
    }
}

/// Whether every field `parseUsage` reads is of the type Go's decoder wants:
/// if one is not, the whole line is passed over.
pub(crate) fn sound(v: &Val) -> bool {
    if !matches!(v, Val::Obj(_) | Val::Null) {
        return false;
    }
    let fits = |w: &View, names: &[(&str, Kind)]| names.iter().all(|&(n, k)| w.fits(n, k));
    let counts = |c: &View| {
        fits(
            c,
            &[
                ("input_tokens", Kind::Whole),
                ("cache_read_input_tokens", Kind::Whole),
                ("cache_creation_input_tokens", Kind::Whole),
            ],
        )
    };
    let root = v.view();
    let payload = root.obj("payload");
    let info = payload.obj("info");
    let message = root.obj("message");
    fits(
        &root,
        &[
            ("type", Kind::Text),
            ("timestamp", Kind::Text),
            ("version", Kind::Text),
            ("effort", Kind::Text),
            ("isSidechain", Kind::Flag),
            ("isMeta", Kind::Flag),
            ("payload", Kind::Object),
            ("message", Kind::Object),
        ],
    ) && fits(
        &payload,
        &[
            ("type", Kind::Text),
            ("model", Kind::Text),
            ("effort", Kind::Text),
            ("cli_version", Kind::Text),
            ("thread_settings", Kind::Object),
            ("info", Kind::Object),
        ],
    ) && fits(
        &payload.obj("thread_settings"),
        &[("model", Kind::Text), ("reasoning_effort", Kind::Text)],
    ) && fits(
        &info,
        &[
            ("last_token_usage", Kind::Object),
            ("model_context_window", Kind::Whole),
        ],
    ) && counts(&info.obj("last_token_usage"))
        && fits(&message, &[("model", Kind::Text), ("usage", Kind::Object)])
        && counts(&message.obj("usage"))
}

fn tokens(c: &View, name: &str) -> i64 {
    c.int(name)
}

/// Whether a line shows that a turn has started. A command the harness runs
/// itself, such as `/clear`, starts none.
fn records_turn(root: &View, cli: &str) -> bool {
    let typ = root.text("type");
    match cli {
        "Codex" => {
            typ == "turn_context"
                || typ == "event_msg"
                    && matches!(
                        root.obj("payload").text("type"),
                        "task_started" | "task_complete" | "turn_aborted" | "token_count"
                    )
        }
        "Claude Code" => {
            if root.flag("isSidechain") || root.flag("isMeta") {
                return false;
            }
            match root.obj("message").raw("content") {
                Val::Str(text) if typ == "user" => {
                    !text.starts_with("<command-name>") && !text.starts_with("<local-command-")
                }
                _ => typ == "user" || typ == "assistant",
            }
        }
        _ => false,
    }
}

/// Takes one transcript line into `u`, and the context window into `window`.
pub fn parse_usage(line: &[u8], cli: &str, u: &mut Usage, window: &mut i64) {
    let Some(v) = parse::parse(line) else {
        u.may_have_turned();
        return;
    };
    if !matches!(v, Val::Obj(_)) || !sound(&v) {
        u.may_have_turned();
        return;
    }
    let root = v.view();
    let Some((secs, nanos)) = parse::rfc3339(root.text("timestamp")) else {
        return;
    };
    let ms = secs * 1000 + (nanos / 1_000_000) as i64;
    let typ = root.text("type");
    let payload = root.obj("payload");
    let ptype = payload.text("type");
    if records_turn(&root, cli) {
        u.may_have_turned();
    }
    match (cli, typ, ptype) {
        ("Codex", "session_meta", _) => {
            u.version = version_name(payload.text("cli_version")).to_string();
            return;
        }
        ("Codex", "turn_context", _) => {
            let model = model_name(payload.text("model"));
            if !model.is_empty() {
                u.ran(model, effort_name(payload.text("effort")), secs);
            }
            return;
        }
        ("Codex", "event_msg", "thread_settings_applied") => {
            let set = payload.obj("thread_settings");
            let model = model_name(set.text("model"));
            if !model.is_empty() {
                u.ran(model, effort_name(set.text("reasoning_effort")), secs);
            }
            return;
        }
        ("Codex", "event_msg", "task_started") | ("Claude Code", "user", _) => {
            if u.turn_start != NO_TURN {
                u.turn_start = ms;
            }
            return;
        }
        ("Codex", "event_msg", "task_complete") => {
            if u.turn_start > 0 && ms >= u.turn_start {
                u.latency = ms - u.turn_start;
            }
            u.turn_start = 0;
            return;
        }
        _ => {}
    }
    let n = match cli {
        "Codex" => {
            let info = payload.obj("info");
            let Some(last) = info.ptr("last_token_usage") else {
                return;
            };
            if typ != "event_msg" || ptype != "token_count" {
                return;
            }
            let w = info.int("model_context_window");
            if w > 0 {
                *window = w;
            }
            tokens(&last, "input_tokens")
        }
        "Claude Code" => {
            let message = root.obj("message");
            let Some(usage) = message.ptr("usage") else {
                return;
            };
            let raw = message.text("model");
            if typ != "assistant" || root.flag("isSidechain") || raw == "<synthetic>" {
                return;
            }
            if !raw.is_empty() {
                *window = claude_window(raw);
                let model = model_name(raw);
                if !model.is_empty() {
                    u.ran(model, effort_name(root.text("effort")), secs);
                    u.version = version_name(root.text("version")).to_string();
                }
            }
            tokens(&usage, "input_tokens")
                .wrapping_add(tokens(&usage, "cache_creation_input_tokens"))
                .wrapping_add(tokens(&usage, "cache_read_input_tokens"))
        }
        _ => return,
    };
    if cli == "Claude Code" && u.turn_start > 0 && ms >= u.turn_start {
        u.latency = ms - u.turn_start;
        u.turn_start = 0;
    }
    if n < 0 {
        return;
    }
    u.at = secs;
    u.tokens = n;
}
