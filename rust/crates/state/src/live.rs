//! What a pane is doing now, from its screen and its processes. Only current
//! evidence counts: the bottom of the screen, and the processes under the pane.
//! What a transcript or a message says never makes a session busy.

/// How many of the last lines that are not blank are looked at.
const BOTTOM: usize = 14;

/// Programs that always mean work when they run under a pane.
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
    /// The collector has established what it is and that it is no task: the
    /// harness's own second process, or a helper the harness is set up to run.
    /// Never set from a name or an age alone.
    pub helper: bool,
}

/// The pane's first process and the harness the census found under it.
#[derive(Clone, Copy, Debug)]
pub struct Pane {
    pub pid: i64,
    pub dead: bool,
    pub harness: Option<i64>,
}

/// What the processes under a pane say.
#[derive(Clone, Copy, PartialEq)]
enum Under {
    Building,
    /// Only the harness and what is known to be its helper.
    Quiet,
    /// Something runs that may be a task or an idle helper.
    Untold,
}

/// `processes` is `None` where the table could not be read.
pub fn read(screen: &str, pane: Pane, processes: Option<&[Process]>) -> Live {
    if pane.dead {
        return Live {
            state: State::Stopped,
            jobs: 0,
        };
    }
    let screen = screen.replace('’', "'");
    let lines: Vec<&str> = screen.lines().filter(|l| !l.trim().is_empty()).collect();
    let bottom = &lines[lines.len().saturating_sub(BOTTOM)..];
    let jobs = jobs(bottom);
    let under = processes.map(|all| under(pane, all));
    let state = if modal(bottom) {
        State::Modal
    } else if bottom.iter().any(|l| running(l)) || hinted(bottom) {
        State::Working(Work::Screen)
    } else if jobs > 0 {
        State::Working(Work::Background)
    } else if under == Some(Under::Building) {
        State::Working(Work::Process)
    } else if under == Some(Under::Quiet) && waiting_for_input(bottom) {
        State::Idle
    } else {
        State::Unknown
    };
    Live { state, jobs }
}

/// An input line with nothing under it but what a harness draws there: a line
/// that only looks like one, in the middle of output, has output under it. A
/// ">" line, as agy draws and as quotations do, must also stand against the
/// rule of its box.
fn waiting_for_input(bottom: &[&str]) -> bool {
    let Some(at) = bottom.iter().rposition(|l| prompt(l)) else {
        return false;
    };
    let boxed = |i: usize| {
        bottom
            .get(i)
            .is_some_and(|l| l.trim_start().starts_with('─'))
    };
    if bottom[at].trim_start().starts_with('>') && !(at > 0 && boxed(at - 1) || boxed(at + 1)) {
        return false;
    }
    bottom[at + 1..].iter().all(|l| furniture(l))
}

fn furniture(line: &str) -> bool {
    let l = line.trim();
    l.starts_with('─')
        || l.starts_with("⏵⏵")
        || l.contains("for shortcuts")
        || l.contains("for agents")
        // Codex's status line: model, folder, task.
        || l.contains(" · /")
        || l.contains(" · ~")
}

/// The input line of a harness, empty or with text typed or suggested in it.
/// A cursor on a numbered or yes-and-no choice is not one.
fn prompt(line: &str) -> bool {
    let l = line.trim_start();
    let Some(rest) = l.strip_prefix(['❯', '›', '>']) else {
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
        .trim_start_matches(|c: char| c.is_whitespace() || matches!(c, '│' | '❯' | '›' | '>'))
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

/// agy's status line, under its input box: a reply that says the same is above.
fn hinted(bottom: &[&str]) -> bool {
    let Some(at) = bottom.iter().rposition(|l| prompt(l)) else {
        return false;
    };
    bottom[at + 1..].iter().any(|l| {
        let l = l.trim();
        l.starts_with("esc to cancel ") || l.starts_with("Press up to edit queued messages")
    })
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
        let turn = end.find('…').is_some_and(|i| i < 100);
        // A reply's own list and notes use some of these: those need the timer.
        return turn
            && if "·∗*".contains(first) {
                end.ends_with(')') && timed(end)
            } else {
                end.ends_with('…') || end.ends_with(')')
            };
    }
    // Codex: "• Working (34s • esc to interrupt)".
    if matches!(first, '•' | '◦') {
        return rest.starts_with("Working (")
            || rest.starts_with("Waiting for background terminal (");
    }
    false
}

/// Whether a status line counts its time or offers to stop it: "(12s", "(1m".
fn timed(line: &str) -> bool {
    line.contains("esc to interrupt")
        || line.match_indices('(').any(|(i, _)| {
            let rest = &line[i + 1..];
            let digits = rest.len() - rest.trim_start_matches(|c: char| c.is_ascii_digit()).len();
            // A whole time, "12s" or "1m", and not the start of a word.
            digits > 0
                && rest[digits..]
                    .strip_prefix(['h', 'm', 's'])
                    .is_some_and(|after| !after.starts_with(char::is_alphanumeric))
        })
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
        } else if let Some((before, rest)) = l.split_once(" background terminal") {
            // Alone on its line, or after the status of a turn. A reply that
            // says the same has no harness marks around it.
            if rest.trim_start_matches('s').starts_with(" running")
                && (running(l) || rest.contains("/ps to view"))
            {
                let count = before.split_whitespace().next_back();
                total = total.saturating_add(count.and_then(|c| c.parse().ok()).unwrap_or(0));
            }
        }
    }
    total
}

/// Reads the processes under the pane's first one.
fn under(pane: Pane, all: &[Process]) -> Under {
    // The harness counts only if its parents lead to this pane's first process:
    // one reparented, or of another pane, says nothing about this one. It and
    // the processes between are no task of it.
    let mut own = Vec::new();
    let mut up = pane
        .harness
        .and_then(|pid| all.iter().find(|p| p.pid == pid));
    let mut connected = false;
    while let Some(p) = up.filter(|p| !own.contains(&p.pid)) {
        own.push(p.pid);
        connected = p.pid == pane.pid || p.parent == pane.pid;
        if connected {
            break;
        }
        up = all.iter().find(|q| q.pid == p.parent);
    }
    if !connected {
        own.clear();
    }
    // A stopped or ended harness shows its last screen, not what it waits for.
    let live = !own
        .iter()
        .any(|&id| all.iter().any(|p| p.pid == id && p.halted));
    let mut found = vec![pane.pid];
    let mut at = 0;
    let mut told = connected && live;
    while at < found.len() {
        let parent = found[at];
        at += 1;
        for p in all.iter().filter(|p| p.parent == parent) {
            if found.contains(&p.pid) {
                continue;
            }
            found.push(p.pid);
            if p.halted || own.contains(&p.pid) {
                continue;
            }
            if BUILDERS.contains(&p.name.rsplit('/').next().unwrap_or("")) {
                return Under::Building;
            }
            told &= p.helper;
        }
    }
    if told {
        Under::Quiet
    } else {
        Under::Untold
    }
}
