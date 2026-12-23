//! Screens marked captured are the repository's own, taken from real panes with
//! their text replaced. The others are written from the harnesses' wording.

use harnessdoctor_state::detail::{detail, CAPABILITY};
use harnessdoctor_state::live::{read, Process, State, Work};
use harnessdoctor_state::reason::{self, Code};

const CLAUDE_IDLE: &str = include_str!("../../../../tests/screens/claude-idle.txt");
const CLAUDE_WORKING: &str = include_str!("../../../../tests/screens/claude-working.txt");
const CODEX_IDLE: &str = include_str!("../../../../tests/screens/codex-idle.txt");
const CODEX_RECAP: &str = include_str!("../../../../tests/screens/codex-idle-recap.txt");

fn state(screen: &str) -> State {
    read(screen, false, 1, Some(&[])).state
}

fn claude(body: &str, footer: &str) -> String {
    format!("{body}\n────\n❯ \n────\n  ⏵⏵ {footer}\n")
}

#[test]
fn captured_screens() {
    assert_eq!(state(CLAUDE_IDLE), State::Idle);
    assert_eq!(state(CLAUDE_WORKING), State::Working(Work::Screen));
    assert_eq!(state(CODEX_IDLE), State::Idle);
    assert_eq!(state(CODEX_RECAP), State::Idle);
}

#[test]
fn work_outranks_a_prompt() {
    for (screen, work) in [
        (
            claude("⏺ Done.", "auto mode on · 1 shell · esc to interrupt"),
            Work::Background,
        ),
        (
            claude("⏺ Done.", "auto mode on · 2 monitors"),
            Work::Background,
        ),
        (
            claude("✢ Running tests… (12s · esc to interrupt)", "auto mode on"),
            Work::Screen,
        ),
        (
            "• Working (34s • esc to interrupt)\n\n› Ask\n".into(),
            Work::Screen,
        ),
        (
            "  1 background terminal running · /ps to view\n\n› Ask\n".into(),
            Work::Background,
        ),
        ("⣟ Generating\n> \n".into(), Work::Screen),
        ("Thinking  esc to cancel\n> \n".into(), Work::Screen),
        (
            "Press up to edit queued messages\n> \n".into(),
            Work::Screen,
        ),
    ] {
        assert_eq!(state(&screen), State::Working(work), "{screen}");
    }
}

#[test]
fn words_in_a_reply_are_not_work() {
    for body in [
        "⏺ Press esc to interrupt, or wait for 1 shell to end.",
        "⏺ The line said • Working (3s) and then stopped.",
        "  Thought for 12s",
        "✻ Brewed for 1m 34s · done 1:08 PM",
        "⏺ Do you trust the files in this folder? is what it asks.",
    ] {
        assert_eq!(
            state(&claude(body, "auto mode on · esc to interrupt")),
            State::Idle,
            "{body}"
        );
    }
}

#[test]
fn a_modal_is_not_idle_and_keeps_its_jobs() {
    let trust = " Do you trust the files in this folder?\n ❯ 1. Yes, proceed\n   2. No, exit\n";
    assert_eq!(state(trust), State::Modal);
    let live = read(&format!("  ⏵⏵ on · 1 shell\n{trust}"), false, 1, Some(&[]));
    assert_eq!((live.state, live.jobs), (State::Modal, 1));
    assert_eq!(
        state(" Switch model?\n ❯ No, exit\n   Yes, switch\n"),
        State::Modal
    );
    assert_eq!(read(CLAUDE_IDLE, true, 1, Some(&[])).state, State::Stopped);
}

#[test]
fn processes_under_the_pane() {
    let process = |pid, parent, name: &str, halted| Process {
        pid,
        parent,
        name: name.into(),
        halted,
    };
    let with = |table: &[Process]| read(CLAUDE_IDLE, false, 10, Some(table)).state;
    let harness = process(11, 10, "claude", false);
    let build = [
        harness.clone(),
        process(12, 11, "zsh", false),
        process(13, 12, "/usr/bin/cargo", false),
    ];
    assert_eq!(with(&build), State::Working(Work::Process));
    // A helper, a stopped build and another pane's build are not this pane's work.
    let others = [
        harness,
        process(14, 11, "node", false),
        process(15, 11, "cargo", true),
        process(21, 20, "cargo", false),
    ];
    assert_eq!(with(&others), State::Idle);
    assert_eq!(read(CLAUDE_IDLE, false, 10, None).state, State::Unknown);
    assert_eq!(state("some output with no prompt\n"), State::Unknown);
}

#[test]
fn reasons() {
    let code = |text: &str| reason::read(text, &["build-reviewer-1"]).map(|r| r.code);
    for (text, want) in [
        ("Queue clear, nothing to do.", Code::DoneReady),
        ("Waiting on re-review of #117.", Code::WaitingReview),
        ("#117 is waiting on merge.", Code::WaitingMerge),
        (
            "I am waiting for the host lock on the build host.",
            Code::WaitingHost,
        ),
        (
            "Waiting on build-reviewer-1 for the verdict.",
            Code::WaitingSeat,
        ),
        ("One decision for you before I go on.", Code::BlockedRuling),
        ("#114 is waiting on the operator.", Code::BlockedOperator),
        ("All merged. Waiting on review of #5.", Code::WaitingReview),
    ] {
        assert_eq!(code(text), Some(want), "{text}");
    }
    for text in [
        "I was waiting on review, and it came.",
        "It is no longer waiting on merge.",
        "The screen said `waiting on review` earlier.",
        "The rule matches \"waiting on merge\" in text.",
        "```\nwaiting on review\n```",
        "> waiting on review",
        "PreToolUse:Bash hook failed: waiting on review",
        "Waiting on build-reviewer-1-old.",
        "I fixed the parser.",
    ] {
        assert_eq!(code(text), None, "{text}");
    }
    let old = "Waiting on review. One. Two. Three. Four. Five. Six.";
    assert_eq!(code(old), None);
}

#[test]
fn nothing_of_the_reply_leaves() {
    let secret = "sk-live-0123456789";
    let text = format!("Waiting on review of #117 until 19:33Z, key {secret} at https://example.test/a for a@example.test.");
    let found = reason::read(&text, &[]).unwrap();
    assert_eq!(found.summary(), "Waiting · review (#117) until 19:33Z");
    let live = read(CLAUDE_IDLE, false, 1, Some(&[]));
    let sent = detail(&[CAPABILITY], live, Some(found.clone()))
        .unwrap()
        .encode();
    assert_eq!(
        sent,
        r#"{"state_detail":"idle","active_bg_jobs":0,"idle_reason_code":"waiting_review","request":117,"waiting_until":"19:33Z"}"#
    );
    // A receiver that did not ask is sent nothing, and a busy session no reason.
    assert_eq!(detail(&[], live, Some(found.clone())), None);
    let busy = read(CLAUDE_WORKING, false, 1, Some(&[]));
    assert_eq!(detail(&[CAPABILITY], busy, Some(found)).unwrap().idle, None);
}
