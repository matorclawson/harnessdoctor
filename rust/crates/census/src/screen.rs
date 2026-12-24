//! What a screen says by the rules of `config/rules.json`: the port of Go's
//! `decodeRules` and `classify`. The cases are `screen-rules.json` and
//! `rules-file.json` of `contracts/v1/collector`.

use crate::json::{decode, Read};
use crate::regex::Regex;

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

/// An object's fields under the names Go would give them: it takes any case,
/// with the long s and the Kelvin sign. A name twice is refused, where Go
/// merges the two.
fn fields<'a>(value: &'a Read, names: &[&str]) -> Result<Vec<Option<&'a Read>>, String> {
    let mut found = vec![None; names.len()];
    let pairs = match value {
        Read::Null => return Ok(found),
        Read::Object(pairs) => pairs,
        _ => return Err("not an object".into()),
    };
    for (key, value) in pairs {
        let key = key.replace('\u{17f}', "s").replace('\u{212a}', "k");
        if let Some(i) = names.iter().position(|n| key.eq_ignore_ascii_case(n)) {
            if found[i].replace(value).is_some() {
                return Err(format!("{} twice", names[i]));
            }
        }
    }
    Ok(found)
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

/// The state and ID of the first rule that matches.
pub fn classify<'a>(rules: &'a [Rule], screen: &str) -> (&'a str, &'a str) {
    for rule in rules {
        if rule.matches(&bottom(screen, rule.lines)) {
            return (&rule.state, &rule.id);
        }
    }
    ("unknown", "screen.unrecognized")
}
