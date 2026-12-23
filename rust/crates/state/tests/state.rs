//! Screens marked captured are the repository's own, taken from real panes with
//! their text replaced. The others are written from the harnesses' wording.

use harnessdoctor_state::detail::{detail, CAPABILITY};
use harnessdoctor_state::live::{self, Live, Pane, Process, State, Work};
use harnessdoctor_state::reason::{self, Code};

const CLAUDE_IDLE: &str = include_str!("../../../../tests/screens/claude-idle.txt");
const CLAUDE_WORKING: &str = include_str!("../../../../tests/screens/claude-working.txt");
const CODEX_IDLE: &str = include_str!("../../../../tests/screens/codex-idle.txt");
const CODEX_RECAP: &str = include_str!("../../../../tests/screens/codex-idle-recap.txt");

fn process(pid: i64, parent: i64, name: &str) -> Process {
    Process {
        pid,
        parent,
        name: name.into(),
        halted: false,
        helper: false,
    }
}

const PANE: Pane = Pane {
    pid: 10,
    dead: false,
    harness: Some(11),
};

/// The screen over a pane that runs its harness and nothing else.
fn read(screen: &str) -> Live {
    live::read(screen, PANE, Some(&[process(11, 10, "claude")]))
}

fn state(screen: &str) -> State {
    read(screen).state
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
fn captured_agy_screens() {
    let idle = include_str!("../../../../tests/screens/agy-idle.txt");
    let trust = include_str!("../../../../tests/screens/agy-trust-modal.txt");
    assert_eq!(state(idle), State::Idle);
    assert_eq!(state(trust), State::Modal);
    let working = State::Working(Work::Screen);
    let cancel = include_str!("../../../../tests/screens/agy-cancel.txt");
    assert_eq!(state(cancel), working);
    // Its status line says so without the spinner too.
    assert_eq!(state(&cancel.replace('⣷', " ")), working);
    let queued = include_str!("../../../../tests/screens/agy-queued.txt");
    assert_eq!(state(queued), working);
    assert_eq!(state(&queued.replace('⣻', " ")), working);
    let finished = include_str!("../../../../tests/screens/agy-finished-thought.txt");
    assert_eq!(state(finished), State::Idle);
}

#[test]
fn captured_background_jobs() {
    let claude_live = include_str!("../../../../tests/screens/claude-shell-live.txt");
    let claude_done = include_str!("../../../../tests/screens/claude-shell-exited.txt");
    let codex_live = include_str!("../../../../tests/screens/codex-terminal-live.txt");
    let codex_done = include_str!("../../../../tests/screens/codex-terminal-exited.txt");
    let live = read(claude_live);
    assert_eq!(
        (live.state, live.jobs),
        (State::Working(Work::Background), 1)
    );
    assert_eq!(state(claude_done), State::Idle);
    let codex = read(codex_live);
    assert_eq!((codex.state, codex.jobs), (State::Working(Work::Screen), 1));
    // The same words in a reply count nothing.
    let said = codex_done.replace("Worked for 48s", "1 background terminal running");
    assert_eq!((read(&said).state, read(&said).jobs), (State::Idle, 0));
    assert_eq!(state(codex_done), State::Idle);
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
        (
            "────\n>\n────\nesc to cancel    auto · model\n".into(),
            Work::Screen,
        ),
        (
            "────\n>\n────\n  Press up to edit queued messages    auto · model\n".into(),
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
    let live = read(&format!("  ⏵⏵ on · 1 shell\n{trust}"));
    assert_eq!((live.state, live.jobs), (State::Modal, 1));
    assert_eq!(
        state(" Switch model?\n ❯ No, exit\n   Yes, switch\n"),
        State::Modal
    );
    let dead = Pane { dead: true, ..PANE };
    assert_eq!(
        live::read(CLAUDE_IDLE, dead, Some(&[])).state,
        State::Stopped
    );
}

#[test]
fn processes_under_the_pane() {
    let harness = process(11, 10, "claude");
    let with = |more: &[Process]| {
        let mut table = vec![harness.clone()];
        table.extend_from_slice(more);
        live::read(CLAUDE_IDLE, PANE, Some(&table)).state
    };
    let shell = process(12, 11, "zsh");
    assert_eq!(
        with(&[shell.clone(), process(13, 12, "/usr/bin/cargo")]),
        State::Working(Work::Process)
    );
    // A script, a remote build, a sleeping shell: not known to be work, never idle.
    for name in ["python3", "node", "ssh", "sleep"] {
        assert_eq!(
            with(&[shell.clone(), process(13, 12, name)]),
            State::Unknown,
            "{name}"
        );
        assert_eq!(with(&[process(13, 11, name)]), State::Unknown, "{name}");
    }
    // A task given as soon as the harness began is no helper for being early.
    assert_eq!(with(&[process(13, 11, "python3")]), State::Unknown);
    // A known helper, a stopped build and another pane's.
    let mut helper = process(14, 11, "node");
    helper.helper = true;
    let mut stopped = process(15, 11, "cargo");
    stopped.halted = true;
    let others = [helper, stopped, process(21, 20, "cargo")];
    assert_eq!(with(&others), State::Idle);
    assert_eq!(live::read(CLAUDE_IDLE, PANE, None).state, State::Unknown);
    let unfound = Pane {
        harness: None,
        ..PANE
    };
    assert_eq!(
        live::read(CLAUDE_IDLE, unfound, Some(&[])).state,
        State::Unknown
    );
}

#[test]
fn the_harness_must_be_under_the_pane() {
    let state = |table: &[Process], harness| {
        let pane = Pane { harness, ..PANE };
        live::read(CLAUDE_IDLE, pane, Some(table)).state
    };
    let wrapped = [process(11, 10, "zsh"), process(12, 11, "claude")];
    assert_eq!(state(&wrapped, Some(12)), State::Idle);
    assert_eq!(state(&[process(10, 1, "claude")], Some(10)), State::Idle);
    // Missing, reparented, and in another pane.
    assert_eq!(state(&[], Some(11)), State::Unknown);
    assert_eq!(state(&[process(11, 1, "claude")], Some(11)), State::Unknown);
    let other = [process(20, 1, "zsh"), process(21, 20, "claude")];
    assert_eq!(state(&other, Some(21)), State::Unknown);
}

#[test]
fn a_prompt_in_output_is_not_the_input_line() {
    assert_eq!(state("some output with no prompt\n"), State::Unknown);
    assert_eq!(state("$ cat notes\n>\nmore output\n"), State::Unknown);
    assert_eq!(state("a diff ends here\n>\n"), State::Unknown);
    assert_eq!(state("> a quoted line\n"), State::Unknown);
    assert_eq!(
        state("❯ an earlier message\n⏺ Reading files\n"),
        State::Unknown
    );
    assert_eq!(state("────\n>\n────\n  ? for shortcuts\n"), State::Idle);
}

#[test]
fn a_halted_harness_and_a_bullet_in_a_reply() {
    let mut stopped = process(11, 10, "claude");
    stopped.halted = true;
    assert_eq!(
        live::read(CLAUDE_IDLE, PANE, Some(&[stopped])).state,
        State::Unknown
    );
    for body in [
        "* Read the rest of the file…",
        "· and so on…",
        "* See the notes (all of them)…",
    ] {
        assert_eq!(state(&claude(body, "auto mode on")), State::Idle, "{body}");
    }
    let spinner = claude("* Billowing… (1m 36s · ↓ 8.8k tokens)", "auto mode on");
    assert_eq!(state(&spinner), State::Working(Work::Screen));
}

#[test]
fn unresolved_wording_and_dotted_names() {
    let code = |text: &str| reason::read(text, &[]).map(|r| r.code);
    for text in [
        "Waiting on review of #118. Review of #118 is still unresolved.",
        "Waiting on review of #118. The review is not yet completed.",
        "Waiting on review of #118. It will merge when the review is completed.",
        "Waiting on review of #118. The review hasn't been resolved.",
    ] {
        assert_eq!(code(text), Some(Code::WaitingReview), "{text}");
    }
    let found = reason::read("Waiting on reviewer.one.", &["reviewer", "reviewer.one"]).unwrap();
    assert_eq!(found.seat.as_deref(), Some("reviewer.one"));
    assert_eq!(
        reason::read("Waiting on reviewer_two.", &["reviewer"]),
        None
    );
}

#[test]
fn words_that_only_look_like_a_status() {
    for body in [
        "* The cache stays warm… (1month retention)",
        "* Kept for a while… (3hops away)",
        "  Press Ctrl-C or esc to cancel",
        "  esc to cancel closes the dialog",
        "  Press up to edit queued messages is the hint.",
    ] {
        assert_eq!(state(&claude(body, "auto mode on")), State::Idle, "{body}");
    }
    let found = reason::read(
        "Waiting on review of #118. The review hasn\u{2019}t been resolved.",
        &[],
    );
    assert_eq!(found.map(|r| r.code), Some(Code::WaitingReview));
    let trust = " This session hasn\u{2019}t worked here before.\n ❯ No, exit\n";
    assert_eq!(state(trust), State::Modal);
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
        (
            "Waiting on review. Review completed; queue clear.",
            Code::DoneReady,
        ),
        (
            "Waiting on the operator. The build completed.",
            Code::BlockedOperator,
        ),
        (
            "Waiting on review of #5. Review of #3 completed.",
            Code::WaitingReview,
        ),
        (
            "Waiting on merge. The review was approved.",
            Code::WaitingMerge,
        ),
        (
            "The build completed and I am waiting on the operator.",
            Code::BlockedOperator,
        ),
        ("Review completed, waiting on merge.", Code::WaitingMerge),
        (
            "I was waiting on review, but now I am waiting on merge.",
            Code::WaitingMerge,
        ),
        ("All merged, waiting on review.", Code::WaitingReview),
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
        "Waiting on review. Queue clear.",
        "Review is not required; waiting on review was resolved.",
        "Waiting on merge. It has landed.",
        "Waiting on review, queue clear.",
        "Waiting on merge and it has landed.",
    ] {
        assert_eq!(code(text), None, "{text}");
    }
    // A number and a time belong to the clause that names them, and to no other.
    for (text, want) in [
        (
            "#117 is merged, waiting on review of #118 until 19:33Z.",
            (Some(118), Some((19, 33))),
        ),
        (
            "#117 is merged, waiting on review until 19:33Z.",
            (None, Some((19, 33))),
        ),
        (
            "The build runs until 19:33Z, waiting on review of #118.",
            (Some(118), None),
        ),
        ("Waiting on merge of #5 after #6.", (None, None)),
    ] {
        let found = reason::read(text, &[]).unwrap();
        assert_eq!((found.request, found.until), want, "{text}");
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
    let live = read(CLAUDE_IDLE);
    let sent = detail(&[CAPABILITY], live, Some(found.clone()))
        .unwrap()
        .encode();
    assert_eq!(
        sent,
        r#"{"state_detail":"idle","active_bg_jobs":0,"idle_reason_code":"waiting_review","request":117,"waiting_until":"19:33Z"}"#
    );
    // A receiver that did not ask is sent nothing, and a busy session no reason.
    assert_eq!(detail(&[], live, Some(found.clone())), None);
    let busy = read(CLAUDE_WORKING);
    assert_eq!(detail(&[CAPABILITY], busy, Some(found)).unwrap().idle, None);
}
