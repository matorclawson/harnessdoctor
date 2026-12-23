//! The new fields a Rust collector sends about a session, and what a receiver
//! takes of them. No text crosses: the receiver words the label and the summary
//! itself from the code and its numbers.

use crate::live::{Live, State, Work};
use crate::reason::{Code, Reason};

/// The capability a receiver names before a collector sends any of this. A Go
/// server names none and refuses unknown fields, so it is sent nothing new.
pub const CAPABILITY: &str = "session-detail.v1";

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Detail {
    pub state_detail: &'static str,
    pub active_bg_jobs: u32,
    pub idle: Option<Reason>,
}

/// The detail to send, or `None` for a receiver that has not asked for it.
/// An idle reason annotates an idle session and never makes one idle.
pub fn detail(capabilities: &[&str], live: Live, reason: Option<Reason>) -> Option<Detail> {
    capabilities.contains(&CAPABILITY).then(|| Detail {
        state_detail: match live.state {
            State::Working(Work::Screen) => "working_turn",
            State::Working(Work::Background) => "working_background",
            State::Working(Work::Process) => "working_process",
            State::Modal => "stuck_modal",
            State::Stopped => "stopped",
            State::Idle => "idle",
            State::Unknown => "unknown",
        },
        active_bg_jobs: live.jobs,
        idle: reason.filter(|_| live.state == State::Idle),
    })
}

impl Detail {
    pub fn needs_attention(&self) -> bool {
        self.state_detail == "stuck_modal"
            || self.idle.as_ref().is_some_and(|r| r.code.needs_attention())
    }

    /// One JSON object. Every string in it is one of the fixed ones above or a
    /// seat name, which is checked for its letters.
    pub fn encode(&self) -> String {
        let mut out = format!(
            "{{\"state_detail\":\"{}\",\"active_bg_jobs\":{}",
            self.state_detail, self.active_bg_jobs
        );
        if let Some(r) = &self.idle {
            out.push_str(&format!(",\"idle_reason_code\":\"{}\"", r.code.name()));
            if let Some(n) = r.request {
                out.push_str(&format!(",\"request\":{n}"));
            }
            if let Some(s) = r.seat.as_deref().filter(|s| plain(s)) {
                out.push_str(&format!(",\"waiting_seat\":\"{s}\""));
            }
            if let Some((h, m)) = r.until {
                out.push_str(&format!(",\"waiting_until\":\"{h:02}:{m:02}Z\""));
            }
        }
        out.push('}');
        out
    }
}

fn plain(name: &str) -> bool {
    (1..=64).contains(&name.len())
        && name
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b"-_.".contains(&b))
}

/// Whether a receiver takes a reason code.
pub fn known(code: &str) -> bool {
    Code::from_name(code).is_some()
}
