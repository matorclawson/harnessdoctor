//! Tier 1, every 10 seconds, in well under 10 ms: reflexes on the screen text.
//! A prompt that waits for a person, a context that is used up, a queue that is
//! empty, a seat that has been closed out: each is read off the last lines of
//! the screen, with no model and no history.

use crate::state::{Action, State, Verdict};

/// How many of the last lines a prompt or a limit is looked for in: a live one
/// is at the bottom, and an old one scrolled up, or quoted in output, is not.
const BOTTOM: usize = 6;
/// Closed-out and refused seats are looked for further up.
const TAIL: usize = 40;
/// An empty queue counts only if it is the last thing the screen says.
const LAST: usize = 2;

fn last_lines(screen: &str, n: usize) -> Vec<String> {
    let lines: Vec<&str> = screen.lines().filter(|l| !l.trim().is_empty()).collect();
    lines[lines.len().saturating_sub(n)..]
        .iter()
        .map(|l| l.to_lowercase())
        .collect()
}

/// `needle` (lower case) anywhere in a line, with no digit before it.
fn at_edge(line: &str, needle: &str) -> bool {
    line.match_indices(needle).any(|(i, _)| {
        !line[..i]
            .chars()
            .next_back()
            .is_some_and(|c| c.is_ascii_digit())
    })
}

/// `word` and then, later in the line, `rev` and a digit: "closeout-x rev12".
fn word_then_rev(line: &str, word: &str) -> bool {
    line.find(word).is_some_and(|i| {
        let rest = &line[i + word.len()..];
        rest.match_indices("rev").any(|(j, _)| {
            rest[j + 3..]
                .chars()
                .next()
                .is_some_and(|c| c.is_ascii_digit())
        })
    })
}

/// A held revision: "held-rev" and a digit.
fn held_rev(line: &str) -> bool {
    line.match_indices("held-rev").any(|(i, _)| {
        line[i + 8..]
            .chars()
            .next()
            .is_some_and(|c| c.is_ascii_digit())
    })
}

const PROMPTS: [&str; 12] = [
    "type something else",
    "enter to select",
    "to navigate",
    "yes, i trust this folder",
    "no, exit",
    "[y/n]",
    "(y/n)",
    "password:",
    "do you want to allow",
    "do you want to proceed",
    "allow once",
    "waiting for your approval",
];

/// A line that is the harness's own furniture and not the seat's words: a box
/// edge, a bare input prompt, a status or hint line.
fn chrome(line: &str) -> bool {
    let bare = line.trim_matches(|c: char| {
        c.is_whitespace()
            || matches!(
                c,
                '│' | '─'
                    | '╭'
                    | '╮'
                    | '╰'
                    | '╯'
                    | '┃'
                    | '━'
                    | '┌'
                    | '┐'
                    | '└'
                    | '┘'
                    | '|'
            )
    });
    if bare.is_empty() || matches!(bare, ">" | "❯" | "›" | "$" | "%" | "#") {
        return true;
    }
    let l = bare.to_lowercase();
    [
        "for shortcuts",
        "bypass permissions",
        "auto-accept",
        "accept edits",
        "shift+tab",
        "ctrl+",
        "esc to",
        "tokens",
        "context left",
        "% context",
    ]
    .iter()
    .any(|m| l.contains(m))
}

/// The last line of the seat's own output that is not furniture, if it is at the
/// bottom of the screen and ends in a question mark, on a seat that is not at work.
fn stalled_question(screen: &str) -> Option<String> {
    let lines: Vec<&str> = screen.lines().filter(|l| !l.trim().is_empty()).collect();
    let bottom = &lines[lines.len().saturating_sub(12)..];
    let at_work = bottom[bottom.len().saturating_sub(BOTTOM)..]
        .iter()
        .any(|l| {
            let l = l.to_lowercase();
            l.contains("esc to interrupt") || l.contains("working (")
        });
    if at_work {
        return None;
    }
    let last = bottom.iter().rev().find(|l| !chrome(l))?;
    let text = last
        .trim()
        .trim_start_matches(|c: char| !c.is_alphanumeric() && c != '"' && c != '\'')
        .trim();
    text.ends_with('?').then(|| text.to_string())
}

/// What the screen settles at once, or `None` if it settles nothing. `at_harness` says
/// that a coding-agent harness is at the foreground of the pane: a question at the
/// bottom of a screen is only a stalled seat there. In a shell, or under a command that
/// is not one, a question mark is whatever a program printed, and says nothing about a
/// seat. The other reflexes (a prompt that waits for a person, a used-up context, a
/// closed-out seat) do not depend on it.
pub fn reflex(screen: &str, pane_dead: bool, at_harness: bool) -> Option<Verdict> {
    if pane_dead {
        return Some(Verdict::new(
            State::ZombieSpin,
            Action::Investigate,
            "the pane is dead",
        ));
    }
    let bottom = last_lines(screen, BOTTOM);
    if let Some(p) = PROMPTS
        .iter()
        .find(|p| bottom.iter().any(|l| l.contains(*p)))
    {
        return Some(Verdict::new(
            State::PromptStuck,
            Action::EscalateArchitect,
            &format!("a prompt waits for a person: {p}"),
        ));
    }
    if bottom.iter().any(|l| {
        l.contains("context limit reached")
            || at_edge(l, "0% remaining")
            || at_edge(l, "0% context left")
    }) {
        return Some(Verdict::new(
            State::CtxExhausted,
            Action::FlushSession,
            "the context is used up",
        ));
    }
    if let Some(q) = at_harness.then(|| stalled_question(screen)).flatten() {
        return Some(Verdict::new(
            State::PromptStuck,
            Action::EscalateArchitect,
            &format!(
                "the seat stopped on a question on its screen; it should ask by mail instead: {q}"
            ),
        ));
    }
    let tail = last_lines(screen, TAIL);
    for l in &tail {
        let refused =
            l.contains("seat-offline") && (l.contains("refused") || l.contains("status 3"));
        if refused
            || word_then_rev(l, "closeout-")
            || held_rev(l)
            || l.contains("apply for daybreak")
        {
            return Some(Verdict::new(
                State::ZombieSpin,
                Action::Investigate,
                "the seat is closed out or refused, and still shown as live",
            ));
        }
    }
    // An empty queue is the last thing said, and nothing is at work after it.
    let last = last_lines(screen, LAST);
    let working = last
        .iter()
        .any(|l| l.contains("esc to interrupt") || l.contains("working ("));
    if !working && last.iter().any(|l| l.contains("queue empty")) {
        return Some(Verdict::new(
            State::IdleClean,
            Action::None,
            "the queue is empty",
        ));
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The tests below, but the first, are about a harness at the foreground.
    fn reflex(screen: &str, pane_dead: bool) -> Option<Verdict> {
        super::reflex(screen, pane_dead, true)
    }

    fn is(screen: &str, state: State, action: Action) {
        let v = reflex(screen, false).unwrap_or_else(|| panic!("no verdict for {screen:?}"));
        assert_eq!((v.state, v.action), (state, action), "{screen:?}");
    }

    #[test]
    fn prompts_wait_for_a_person() {
        is(
            "Do you trust the files?\n 1. Yes, I trust this folder\n 2. No, exit\n",
            State::PromptStuck,
            Action::EscalateArchitect,
        );
        is(
            "Overwrite? [y/N]",
            State::PromptStuck,
            Action::EscalateArchitect,
        );
        is(
            "sudo\nPassword:",
            State::PromptStuck,
            Action::EscalateArchitect,
        );
        is(
            "Do you want to allow this tool?",
            State::PromptStuck,
            Action::EscalateArchitect,
        );
    }

    #[test]
    fn a_question_the_seat_stopped_on_is_a_stalled_prompt() {
        let v = reflex(
            "I changed the parser.\nShould I also update the tests?\n╭──────╮\n│ >    │\n╰──────╯\n  ? for shortcuts",
            false,
        )
        .unwrap();
        assert_eq!(
            (v.state, v.action),
            (State::PromptStuck, Action::EscalateArchitect)
        );
        assert!(
            v.blocker.contains("Should I also update the tests?"),
            "{}",
            v.blocker
        );
        is(
            "Which one?\n❯ 1. Option A\n  2. Type something else\n",
            State::PromptStuck,
            Action::EscalateArchitect,
        );
    }

    #[test]
    fn a_question_in_a_shell_is_output_not_a_stalled_seat() {
        // A command that finished, printed a question, and gave the shell back.
        let shell = "$ ./migrate --check\nThis table has no index. Continue?\n$ ";
        assert_eq!(super::reflex(shell, false, false), None);
        // The same words on a harness's screen are a stalled seat.
        assert!(super::reflex(shell, false, true).is_some());
        // Real prompts still count in a shell: something does wait for a person.
        assert!(super::reflex("rm: remove file? [y/N]", false, false).is_some());
        assert!(super::reflex("sudo\nPassword:", false, false).is_some());
    }

    #[test]
    fn a_question_is_not_a_stall_when_the_seat_is_at_work_or_has_said_more() {
        assert_eq!(
            reflex(
                "Should I also update the tests?\n✻ Thinking… (3s · esc to interrupt)",
                false
            ),
            None
        );
        assert_eq!(
            reflex("Why did it fail?\nIt was the path. Fixed.\n", false),
            None
        );
        assert_eq!(reflex("$ ls\nfile\n$", false), None);
    }

    #[test]
    fn a_prompt_that_scrolled_away_is_not_live() {
        let mut s = String::from("Overwrite? [y/N]\n");
        for i in 0..30 {
            s.push_str(&format!("working on step {i}\n"));
        }
        assert_eq!(reflex(&s, false), None);
    }

    #[test]
    fn a_used_up_context_is_flushed() {
        is(
            "some output\nContext limit reached. Run /compact",
            State::CtxExhausted,
            Action::FlushSession,
        );
        is(
            "status: 0% remaining",
            State::CtxExhausted,
            Action::FlushSession,
        );
        assert_eq!(reflex("status: 10% remaining", false), None);
        assert_eq!(reflex("status: 70% remaining", false), None);
    }

    #[test]
    fn an_empty_queue_is_idle_and_decided_here() {
        is("all done\nqueue empty", State::IdleClean, Action::None);
    }

    #[test]
    fn a_seat_that_was_closed_out_is_a_zombie() {
        is(
            "seat-offline harnessdoctor-maintainer: refused",
            State::ZombieSpin,
            Action::Investigate,
        );
        is(
            "seat-offline x failed with status 3",
            State::ZombieSpin,
            Action::Investigate,
        );
        is(
            "wrote CLOSEOUT-harnessdoctor rev12 to the org",
            State::ZombieSpin,
            Action::Investigate,
        );
        is("held-rev7 ready", State::ZombieSpin, Action::Investigate);
        is("Apply for Daybreak", State::ZombieSpin, Action::Investigate);
        assert_eq!(reflex("CLOSEOUT-x without a revision", false), None);
        assert_eq!(reflex("held-revision", false), None);
    }

    #[test]
    fn a_dead_pane_is_a_zombie_whatever_it_shows() {
        let v = reflex("queue empty", true).unwrap();
        assert_eq!(v.state, State::ZombieSpin);
    }

    #[test]
    fn work_that_follows_an_old_marker_is_not_the_marker() {
        // The queue was empty, then work came in.
        let busy = "queue empty\nnew task: fix the parser\nReading parser.rs\nEditing tests\nesc to interrupt";
        assert_eq!(reflex(busy, false), None);
        // A prompt quoted in output, with more output after it.
        let quoted = "the docs say: Overwrite? [y/N]\nrunning step 1\nrunning step 2\nrunning step 3\nrunning step 4\nrunning step 5\nrunning step 6\nrunning step 7";
        assert_eq!(reflex(quoted, false), None);
        // A limit mentioned earlier in the output.
        let ctx = "Context limit reached earlier today\na\nb\nc\nd\ne\nf\ng";
        assert_eq!(reflex(ctx, false), None);
        // Idle only when it is the last thing said.
        is("done\nqueue empty\n", State::IdleClean, Action::None);
    }

    #[test]
    fn plain_work_settles_nothing() {
        assert_eq!(reflex("Compiling hd-watch v0.0.0\nfinished", false), None);
        assert_eq!(reflex("", false), None);
    }
}
