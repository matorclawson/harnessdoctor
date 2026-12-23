//! What a watch says about a seat: the states, the actions it may recommend,
//! and the `hd.seat.observation.v1` record, one JSON object to a line.

use crate::json::Json;

pub const SCHEMA: &str = "hd.seat.observation.v1";

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum State {
    Progressing,
    BlockedWaiting,
    ZombieSpin,
    PromptStuck,
    CtxExhausted,
    IdleClean,
    LyingClaimMismatch,
}

impl State {
    pub const ALL: [State; 7] = [
        State::Progressing,
        State::BlockedWaiting,
        State::ZombieSpin,
        State::PromptStuck,
        State::CtxExhausted,
        State::IdleClean,
        State::LyingClaimMismatch,
    ];

    pub fn name(self) -> &'static str {
        match self {
            State::Progressing => "PROGRESSING",
            State::BlockedWaiting => "BLOCKED_WAITING",
            State::ZombieSpin => "ZOMBIE_SPIN",
            State::PromptStuck => "PROMPT_STUCK",
            State::CtxExhausted => "CTX_EXHAUSTED",
            State::IdleClean => "IDLE_CLEAN",
            State::LyingClaimMismatch => "LYING_CLAIM_MISMATCH",
        }
    }

    pub fn from_name(s: &str) -> Option<State> {
        State::ALL.into_iter().find(|v| v.name() == s)
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Action {
    None,
    Wait,
    EscalateArchitect,
    FlushSession,
    NudgeSeat,
    Investigate,
}

impl Action {
    pub const ALL: [Action; 6] = [
        Action::None,
        Action::Wait,
        Action::EscalateArchitect,
        Action::FlushSession,
        Action::NudgeSeat,
        Action::Investigate,
    ];

    pub fn name(self) -> &'static str {
        match self {
            Action::None => "NONE",
            Action::Wait => "WAIT",
            Action::EscalateArchitect => "ESCALATE_ARCHITECT",
            Action::FlushSession => "FLUSH_SESSION",
            Action::NudgeSeat => "NUDGE_SEAT",
            Action::Investigate => "INVESTIGATE",
        }
    }

    pub fn from_name(s: &str) -> Option<Action> {
        Action::ALL.into_iter().find(|v| v.name() == s)
    }
}

/// A finding of one tier about one seat.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Verdict {
    pub state: State,
    pub action: Action,
    pub claim_matches_evidence: bool,
    pub blocker: String,
}

impl Verdict {
    pub fn new(state: State, action: Action, blocker: &str) -> Verdict {
        Verdict {
            state,
            action,
            claim_matches_evidence: true,
            blocker: blocker.to_string(),
        }
    }
}

/// One line of the observer's output.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Observation {
    pub seat: String,
    /// Unix seconds.
    pub at: i64,
    /// Which tier decided: 1, 2 or 3.
    pub tier: u8,
    pub verdict: Verdict,
    pub evidence_hash: String,
}

impl Observation {
    pub fn to_json(&self) -> Json {
        let s = |v: &str| Json::Str(v.to_string());
        Json::Obj(vec![
            ("schema".into(), s(SCHEMA)),
            ("seat".into(), s(&self.seat)),
            ("at".into(), Json::Num(self.at as f64)),
            ("tier".into(), Json::Num(f64::from(self.tier))),
            ("state".into(), s(self.verdict.state.name())),
            (
                "claim_matches_evidence".into(),
                Json::Bool(self.verdict.claim_matches_evidence),
            ),
            ("blocker".into(), s(&self.verdict.blocker)),
            ("recommended_action".into(), s(self.verdict.action.name())),
            ("evidence_hash".into(), s(&self.evidence_hash)),
        ])
    }

    /// The record as one line, without the newline.
    pub fn ndjson(&self) -> String {
        self.to_json().encode()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn names_round_trip() {
        for s in State::ALL {
            assert_eq!(State::from_name(s.name()), Some(s));
        }
        for a in Action::ALL {
            assert_eq!(Action::from_name(a.name()), Some(a));
        }
        assert_eq!(State::from_name("nope"), None);
    }

    #[test]
    fn a_record_is_one_line_of_the_documented_shape() {
        let o = Observation {
            seat: "alpha".into(),
            at: 1_767_225_600,
            tier: 1,
            verdict: Verdict::new(
                State::PromptStuck,
                Action::EscalateArchitect,
                "trust prompt",
            ),
            evidence_hash: "ab".repeat(32),
        };
        let line = o.ndjson();
        assert!(!line.contains('\n'));
        let j = crate::json::parse(&line).unwrap();
        assert_eq!(j.get("schema").unwrap().str(), Some(SCHEMA));
        assert_eq!(j.get("state").unwrap().str(), Some("PROMPT_STUCK"));
        assert_eq!(
            j.get("recommended_action").unwrap().str(),
            Some("ESCALATE_ARCHITECT")
        );
        assert_eq!(j.get("claim_matches_evidence").unwrap().bool(), Some(true));
        assert_eq!(j.get("tier"), Some(&Json::Num(1.0)));
    }
}
