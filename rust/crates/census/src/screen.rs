//! What a screen says by the rules of `config/rules.json`: the port of Go's
//! `classify`. The cases are `contracts/v1/collector/screen-rules.json`.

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
        let text: Vec<char> = bottom(screen, rule.lines).chars().collect();
        if rule.pattern.is_match(&text) {
            return (&rule.state, &rule.id);
        }
    }
    ("unknown", "screen.unrecognized")
}
