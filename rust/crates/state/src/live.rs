//! What a pane is doing now, from its screen and its processes. Only current
//! evidence counts: the bottom of the screen, and the processes under the pane.
//! What a transcript or a message says never makes a session busy.

/// How many of the last lines that are not blank are looked at.
const BOTTOM: usize = 14;

/// Programs that mean work when they run under a pane. A harness, a language
/// runtime and ssh are not here: helpers and idle connections run as those.
const BUILDERS: [&str; 7] = ["cargo", "rustc", "make", "pytest", "vitest", "ffmpeg", "go"];

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Work {
    /// The harness says a turn is running.
    Screen,
    /// The harness says it has background shells, terminals or monitors.
    Background,
    /// A build or test runs under the pane.
    Process,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum State {
    Working(Work),
    /// A question the harness cannot pass without a person.
    Modal,
    Stopped,
    /// A prompt, and nothing else that says otherwise.
    Idle,
    Unknown,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Live {
    pub state: State,
    /// Background jobs the harness counts, kept beside a modal too.
    pub jobs: u32,
}

/// One process of the table. `halted` is a stopped or ended one not yet reaped.
#[derive(Clone, Debug)]
pub struct Process {
    pub pid: i64,
    pub parent: i64,
    pub name: String,
    pub halted: bool,
}

/// `processes` is `None` where the table could not be read.
pub fn read(screen: &str, pane_dead: bool, pane_pid: i64, processes: Option<&[Process]>) -> Live {
    if pane_dead {
        return Live {
            state: State::Stopped,
            jobs: 0,
        };
    }
    let lines: Vec<&str> = screen.lines().filter(|l| !l.trim().is_empty()).collect();
    let bottom = &lines[lines.len().saturating_sub(BOTTOM)..];
    let jobs = jobs(bottom);
    let state = if modal(bottom) {
        State::Modal
    } else if bottom.iter().any(|l| running(l)) {
        State::Working(Work::Screen)
    } else if jobs > 0 {
        State::Working(Work::Background)
    } else if processes.is_some_and(|all| building(pane_pid, all)) {
        State::Working(Work::Process)
    } else if processes.is_some() && bottom.iter().any(|l| prompt(l)) {
        State::Idle
    } else {
        State::Unknown
    };
    Live { state, jobs }
}

/// The input line of a harness, empty or with text typed or suggested in it.
/// A cursor on a numbered or yes-and-no choice is not one.
fn prompt(line: &str) -> bool {
    let l = line.trim_start();
    if l.trim_end() == ">" {
        return true;
    }
    let Some(rest) = l.strip_prefix('❯').or_else(|| l.strip_prefix('›')) else {
        return false;
    };
    (rest.is_empty() || rest.starts_with(char::is_whitespace)) && !choice(rest.trim())
}

fn choice(text: &str) -> bool {
    let mut chars = text.chars();
    let numbered = chars.next().is_some_and(|c| c.is_ascii_digit()) && chars.next() == Some('.');
    let l = text.to_lowercase();
    numbered || l.starts_with("no, ") || l.starts_with("yes, ")
}

/// A modal is current only with no input line below it: one scrolled past, or
/// quoted in output, has the prompt under it.
fn modal(bottom: &[&str]) -> bool {
    let Some(at) = bottom.iter().rposition(|l| asks(l)) else {
        return false;
    };
    !bottom[at + 1..].iter().any(|l| prompt(l))
}

fn asks(line: &str) -> bool {
    let l = line
        .trim_start_matches(|c: char| c.is_whitespace() || matches!(c, '│' | '❯' | '›'))
        .to_lowercase();
    let l = l.trim_start_matches(|c: char| c.is_ascii_digit() || matches!(c, '.' | ' '));
    [
        "do you trust",
        "this session hasn't worked here before",
        "switch model?",
        "welcome to antigravity",
        "no, exit",
        "enter to select ·",
    ]
    .iter()
    .any(|m| l.starts_with(m))
}

/// A status line of a turn under way. Each form is anchored where the harness
/// draws it, so that the same words in a reply say nothing.
fn running(line: &str) -> bool {
    let l = line.trim_start();
    let Some(first) = l.chars().next() else {
        return false;
    };
    // agy's braille spinner.
    if ('\u{2800}'..='\u{28ff}').contains(&first) {
        return true;
    }
    let rest = l[first.len_utf8()..].trim_start();
    // Claude Code: "✳ Billowing… (1m 36s · ↓ 8.8k tokens)".
    if "·✢✳✶✻✽∗*".contains(first) && l == line {
        let end = l.trim_end();
        return end.find('…').is_some_and(|i| i < 100)
            && (end.ends_with('…') || end.ends_with(')'));
    }
    // Codex: "• Working (34s • esc to interrupt)".
    if matches!(first, '•' | '◦') {
        return rest.starts_with("Working (")
            || rest.starts_with("Waiting for background terminal (");
    }
    // agy: the hint at the end of its status line, and its queue.
    (l.trim_end().ends_with("esc to cancel")
        && !l.starts_with('⏺')
        && !l.contains("Enter to select"))
        || l.starts_with("Press up to edit queued messages")
}

/// The background jobs a harness counts in its footer: "· 2 shells ·",
/// "1 monitor", "1 background terminal running".
fn jobs(bottom: &[&str]) -> u32 {
    let mut total = 0u32;
    for line in bottom {
        let l = line.trim_start();
        if let Some(footer) = l.strip_prefix("⏵⏵") {
            for part in footer.split('·') {
                let mut words = part.split_whitespace();
                let count = words.next().and_then(|w| w.parse::<u32>().ok());
                let what = words.next().unwrap_or("");
                if matches!(what, "shell" | "shells" | "monitor" | "monitors") {
                    total = total.saturating_add(count.unwrap_or(0));
                }
            }
        } else if let Some((count, rest)) = l.split_once(" background terminal") {
            if rest.trim_start_matches('s').starts_with(" running") {
                total = total.saturating_add(count.parse().unwrap_or(0));
            }
        }
    }
    total
}

/// Whether a builder runs anywhere under the pane's first process.
fn building(pane_pid: i64, all: &[Process]) -> bool {
    let mut under = vec![pane_pid];
    let mut at = 0;
    while at < under.len() {
        let parent = under[at];
        at += 1;
        for p in all.iter().filter(|p| p.parent == parent) {
            if under.contains(&p.pid) {
                continue;
            }
            under.push(p.pid);
            let name = p.name.rsplit('/').next().unwrap_or("");
            if !p.halted && BUILDERS.contains(&name) {
                return true;
            }
        }
    }
    false
}
