//! What a screen says by the rules of `config/rules.json`: the port of Go's
//! `decodeRules` and `classify`. The cases are `screen-rules.json` and
//! `rules-file.json` of `contracts/v1/collector`.

use std::fs::OpenOptions;
use std::io::Read as _;
use std::os::unix::fs::OpenOptionsExt as _;
use std::path::Path;

use crate::json::{decode, fields, Read};
use crate::regex::Regex;

/// The most a rules file may hold. The shipped one is a few kilobytes.
pub const FILE_LIMIT: u64 = 1 << 20;

/// `O_NONBLOCK`, which the standard library does not name: without it, opening
/// a pipe waits for its writer.
#[cfg(target_os = "macos")]
const NONBLOCK: i32 = 0x4;
#[cfg(target_os = "linux")]
const NONBLOCK: i32 = 0o4000;

pub struct Rule {
    id: String,
    state: String,
    lines: usize,
    pattern: Regex,
}

impl Rule {
    /// `lines` is how many of the screen's last non-empty lines the pattern is
    /// matched against, all of it for zero. A pattern outside what the matcher
    /// reads is an error.
    pub fn new(id: &str, state: &str, lines: usize, pattern: &str) -> Result<Rule, String> {
        Ok(Rule {
            id: id.into(),
            state: state.into(),
            lines,
            pattern: Regex::parse(pattern).map_err(|e| format!("rule {id}: {e}"))?,
        })
    }

    pub fn id(&self) -> &str {
        &self.id
    }

    pub fn state(&self) -> &str {
        &self.state
    }

    pub fn lines(&self) -> usize {
        self.lines
    }

    /// Whether the pattern is found in `text`, as it stands.
    pub fn matches(&self, text: &str) -> bool {
        self.pattern.is_match(&text.chars().collect::<Vec<_>>())
    }
}

/// A rules file, read.
pub struct Rules {
    pub revision: String,
    pub rules: Vec<Rule>,
}

fn text(value: Option<&Read>) -> Result<&str, String> {
    match value {
        None | Some(Read::Null) => Ok(""),
        Some(Read::Text(s)) => Ok(s),
        _ => Err("not a string".into()),
    }
}

/// A whole number. Below zero it says what zero says: the whole screen.
fn count(value: Option<&Read>) -> Result<usize, String> {
    match value {
        None | Some(Read::Null) => Ok(0),
        Some(Read::Number(n)) => n
            .parse::<i64>()
            .map(|n| usize::try_from(n).unwrap_or(0))
            .map_err(|_| format!("{n} is not a whole number")),
        _ => Err("not a number".into()),
    }
}

/// Reads a rules file: version 1 or 2, and at least one rule.
pub fn load(source: &[u8]) -> Result<Rules, String> {
    let file = decode(source)?;
    let top = fields(&file, &["version", "revision", "rules"])?;
    let version = count(top[0])?;
    let list = match top[2] {
        Some(Read::List(list)) => list.as_slice(),
        None | Some(Read::Null) => &[],
        _ => return Err("rules is not a list".into()),
    };
    if !(1..=2).contains(&version) || list.is_empty() {
        return Err("invalid rules version or empty rules".into());
    }
    let rules = list
        .iter()
        .map(|rule| {
            let f = fields(rule, &["id", "state", "pattern", "lines"])?;
            Rule::new(text(f[0])?, text(f[1])?, count(f[3])?, text(f[2])?)
        })
        .collect::<Result<_, _>>()?;
    Ok(Rules {
        revision: text(top[1])?.into(),
        rules,
    })
}

/// Reads the rules file at `path`, as a collector does at its start.
///
/// Stricter than Go, which reads whatever is there to its end: it must be a
/// regular file, or a link to one, of no more than [`FILE_LIMIT`] bytes.
pub fn load_file(path: &Path) -> Result<Rules, String> {
    let failed = |e: std::io::Error| format!("{}: {e}", path.display());
    let file = OpenOptions::new()
        .read(true)
        .custom_flags(NONBLOCK)
        .open(path)
        .map_err(failed)?;
    // Asked of what was opened: the path can name something else by now.
    if !file.metadata().map_err(failed)?.is_file() {
        return Err(format!("{}: not a regular file", path.display()));
    }
    let mut source = Vec::new();
    file.take(FILE_LIMIT + 1)
        .read_to_end(&mut source)
        .map_err(failed)?;
    if source.len() as u64 > FILE_LIMIT {
        return Err(format!("{}: over {FILE_LIMIT} bytes", path.display()));
    }
    load(&source)
}

/// The last `n` non-empty lines of a screen, or all of it for zero.
fn bottom(screen: &str, n: usize) -> String {
    if n == 0 {
        return screen.into();
    }
    let mut kept: Vec<&str> = screen
        .split('\n')
        .rev()
        .filter(|l| !l.trim().is_empty())
        .take(n)
        .collect();
    kept.reverse();
    kept.join("\n")
}

/// What tells one screen from another without keeping it: the first 12 bytes
/// of its SHA-256, in hex. Of the captured bytes, as `classify` in `model.go`.
pub fn hash(screen: &[u8]) -> String {
    let mut hex = crate::sha256::hex(screen);
    hex.truncate(24);
    hex
}

/// The state and ID of the first rule that matches.
pub fn classify<'a>(rules: &'a [Rule], screen: &str) -> (&'a str, &'a str) {
    for rule in rules {
        if rule.matches(&bottom(screen, rule.lines)) {
            return (&rule.state, &rule.id);
        }
    }
    ("unknown", "screen.unrecognized")
}
