//! What a harness's status line says of its model before a turn records it:
//! `statusModel` and `showStatus` of `livemodel.go`. The levels `xhigh` and
//! `max` of `agy` are read only here.

use crate::facts::{effort_name, model_name};
use crate::usage::Usage;

/// How many of the last lines of a screen are read: the same words higher up
/// are conversation.
const LINES: usize = 3;

/// Go's `\s`.
fn space(c: char) -> bool {
    matches!(c, '\t' | '\n' | '\x0c' | '\r' | ' ')
}

/// The model and reasoning level the status line of a `cli` screen shows.
pub fn model(cli: &str, screen: &[u8]) -> Option<(String, String)> {
    let screen = String::from_utf8_lossy(screen);
    screen
        .trim_end_matches([' ', '\n'])
        .rsplit('\n')
        .map(|line| line.trim_end_matches(' '))
        .filter(|line| !line.is_empty())
        .take(LINES)
        .find_map(|line| match cli {
            "agy" => agy(line).or_else(|| agy_older(line)),
            "Codex" => codex(line),
            _ => None,
        })
        .map(|(name, level)| {
            let name = name.trim().to_lowercase().replace(' ', "-");
            (
                model_name(&name).to_string(),
                effort_name(&level.to_lowercase()).to_string(),
            )
        })
}

/// Where `word` starts a line or follows a space.
fn starts<'a>(line: &'a str, word: &'a str) -> impl Iterator<Item = usize> + 'a {
    line.match_indices(word)
        .map(|(at, _)| at)
        .filter(move |&at| at == 0 || line[..at].ends_with(space))
}

/// A family such as `Gemini Neon`.
fn family(name: &str) -> bool {
    name.strip_prefix("Gemini ").is_some_and(|rest| {
        (1..=30).contains(&rest.len())
            && rest
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b == b'.' || b == b' ')
    })
}

/// `auto \u{b7} Gemini Neon \u{b7} high`, then the end or more after a `\u{b7}`.
fn agy(line: &str) -> Option<(&str, &str)> {
    const AUTO: &str = "auto \u{b7} ";
    starts(line, AUTO).find_map(|at| {
        let (name, after) = line[at + AUTO.len()..].split_once(" \u{b7} ")?;
        if !family(name) {
            return None;
        }
        ["low", "medium", "high", "xhigh", "max"]
            .into_iter()
            .find(|level| {
                after
                    .strip_prefix(level)
                    .is_some_and(|rest| rest.starts_with(" \u{b7} ") || rest.chars().all(space))
            })
            .map(|level| (name, level))
    })
}

/// The older spelling, `Gemini Neon (High)` at the end of the line.
fn agy_older(line: &str) -> Option<(&str, &str)> {
    let (head, level) = line
        .trim_end_matches(space)
        .strip_suffix(')')?
        .rsplit_once(" (")?;
    if !["Low", "Medium", "High", "Xhigh", "Max"].contains(&level) {
        return None;
    }
    starts(head, "Gemini ")
        .map(|at| &head[at..])
        .find(|name| family(name))
        .map(|name| (name, level))
}

/// `GPT-6 high \u{b7} ~/work`.
fn codex(line: &str) -> Option<(&str, &str)> {
    let (head, folder) = line.trim_start_matches(space).split_once(" \u{b7} ")?;
    let (name, level) = head.rsplit_once(' ')?;
    if !folder.starts_with(['~', '/'])
        || !["minimal", "low", "medium", "high", "xhigh"].contains(&level)
    {
        return None;
    }
    let rest = name.strip_prefix("GPT-")?;
    let digits = |s: &str| s.len() - s.trim_start_matches(|c: char| c.is_ascii_digit()).len();
    let whole = digits(rest);
    if whole == 0 {
        return None;
    }
    let mut rest = &rest[whole..];
    if let Some(part) = rest.strip_prefix('.') {
        let fraction = digits(part);
        if fraction > 0 {
            rest = &part[fraction..];
        }
    }
    let worded = rest.is_empty()
        || rest
            .strip_prefix(['-', ' '])
            .is_some_and(|w| !w.is_empty() && w.bytes().all(|b| b.is_ascii_alphabetic()));
    worded.then_some((name, level))
}

/// Takes what the status line shows over what the last turn recorded. `agy`'s
/// line names a family (`gemini-neon`) of which a record names the version
/// (`gemini-4-neon`); the more exact name stays while they agree.
pub fn show(u: &mut Usage, cli: &str, model: &str, effort: &str, at: i64) {
    if model.is_empty() {
        return;
    }
    let mut same = u.model == model;
    if !same && cli == "agy" && !u.model.is_empty() {
        let have: Vec<&str> = u.model.split('-').collect();
        same = model.split('-').all(|part| have.contains(&part));
    }
    if same {
        if effort.is_empty() || effort == u.effort {
            return;
        }
        let held = u.model.clone();
        u.ran(&held, effort, at);
    } else {
        u.ran(model, effort, at);
    }
}
