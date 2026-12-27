//! What a program in the server's `ghPath` slot does when it signs in as a
//! GitHub App instead of running `gh`: `contracts/v1/server/github-app.json`.
//! This crate holds the parts that need no key and no network; signing and
//! HTTPS are not here yet.

// The same source the census builds, of which only part is used here.
#[allow(dead_code)]
#[path = "../../census/src/json.rs"]
mod json;

use json::{Read, Value};

#[derive(Debug, PartialEq)]
pub enum Command {
    Version,
    /// A GraphQL query to post as the installation of `owner`.
    Query {
        owner: String,
        body: Vec<u8>,
    },
}

/// The command the server's arguments ask for; none for anything else, so
/// that nothing but these queries is ever sent.
pub fn command(args: &[&str]) -> Option<Command> {
    let rest = match args {
        ["--version"] => return Some(Command::Version),
        ["api", "--hostname", "github.com", "graphql", rest @ ..] => rest,
        _ => return None,
    };
    let (query, owner, more) = match rest {
        ["-f", query, "-f", owner] => (query, owner, None),
        ["-f", query, "-f", owner, "-f", more] => (query, owner, Some(more)),
        _ => return None,
    };
    let query = query.strip_prefix("query=").filter(|q| reads_only(q))?;
    let owner = owner.strip_prefix("owner=").filter(|o| name(o, b"-_"))?;
    let mut variables = vec![("owner", Value::Text(owner.as_bytes()))];
    if let Some(more) = more {
        let (name, value) = match more.split_once('=')? {
            ("after", value) if !value.is_empty() => ("after", value),
            ("repo", value) if name(value, b"-_.") => ("repo", value),
            _ => return None,
        };
        variables.push((name, Value::Text(value.as_bytes())));
    }
    Some(Command::Query {
        owner: owner.into(),
        body: json::encode(&Value::Object(vec![
            ("query", Value::Text(query.as_bytes())),
            ("variables", Value::Object(variables)),
        ])),
    })
}

/// Letters, digits and `also`, and not empty.
fn name(value: &str, also: &[u8]) -> bool {
    !value.is_empty()
        && value
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || also.contains(&b))
}

/// Whether `document` is one query and nothing else, in the form the server
/// writes: `query`, its variables, and one block of braces to the end. Anything
/// else GraphQL allows (a second operation, fragments, comments, block strings,
/// default values) is refused.
fn reads_only(document: &str) -> bool {
    let Some(mut rest) = document.strip_prefix("query") else {
        return false;
    };
    if let Some(variables) = rest.strip_prefix('(') {
        let Some((inside, after)) = variables.split_once(')') else {
            return false;
        };
        let plain = |b: u8| b.is_ascii_alphanumeric() || b"_$:!,[] \n".contains(&b);
        if !inside.bytes().all(plain) {
            return false;
        }
        rest = after;
    }
    if !rest.starts_with('{') || rest.contains(r#"""""#) {
        return false;
    }
    let (mut depth, mut text, mut escaped) = (0usize, false, false);
    for (at, c) in rest.char_indices() {
        match c {
            _ if escaped => escaped = false,
            '\\' if text => escaped = true,
            '\n' | '\r' if text => return false,
            '"' => text = !text,
            _ if text => {}
            '#' => return false,
            '{' => depth += 1,
            '}' => {
                depth -= 1;
                if depth == 0 {
                    return rest[at + 1..].trim_ascii().is_empty();
                }
            }
            _ => {}
        }
    }
    false
}

fn base64url(bytes: &[u8]) -> String {
    const DIGITS: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
    let mut out = String::new();
    for chunk in bytes.chunks(3) {
        let n = chunk
            .iter()
            .enumerate()
            .fold(0u32, |n, (i, &b)| n | u32::from(b) << (16 - 8 * i));
        for i in 0..=chunk.len() {
            out.push(char::from(DIGITS[(n >> (18 - 6 * i) & 63) as usize]));
        }
    }
    out
}

/// What the App's private key signs, for the app or client id `app` at `now`
/// in Unix seconds. None for an id that is not letters and digits.
pub fn signing_input(app: &str, now: i64) -> Option<String> {
    if app.is_empty() || !app.bytes().all(|b| b.is_ascii_alphanumeric()) {
        return None;
    }
    // A minute back, for a clock that runs ahead; GitHub allows ten in all.
    let claims = format!(
        r#"{{"iat":{},"exp":{},"iss":"{app}"}}"#,
        now.checked_sub(60)?,
        now.checked_add(540)?
    );
    Some(format!(
        "{}.{}",
        base64url(br#"{"alg":"RS256","typ":"JWT"}"#),
        base64url(claims.as_bytes())
    ))
}

/// The members of an object under `names`.
fn members<'a>(value: &'a Read, names: &[&str]) -> Option<Vec<Option<&'a Read>>> {
    json::fields(value, names).ok()
}

/// The installation that reads `owner`, in one page of the App's installations.
pub fn installation(list: &[u8], owner: &str) -> Option<i64> {
    let Ok(Read::List(list)) = json::decode(list) else {
        return None;
    };
    list.iter().find_map(|item| {
        let found = members(item, &["id", "account", "suspended_at"])?;
        let login = members(found[1]?, &["login"])?[0]?;
        let named = matches!(login, Read::Text(l) if l.eq_ignore_ascii_case(owner));
        match (found[0]?, found[2]) {
            (Read::Number(id), None | Some(Read::Null)) if named => {
                id.parse().ok().filter(|&id| id > 0)
            }
            _ => None,
        }
    })
}

/// The token GitHub answered with, only if it can stand in a header.
pub fn token(answer: &[u8]) -> Option<String> {
    let value = json::decode(answer).ok()?;
    match members(&value, &["token"])?[0]? {
        Read::Text(t) if !t.is_empty() && t.bytes().all(|b| b.is_ascii_graphic()) => {
            Some(t.clone())
        }
        _ => None,
    }
}

/// What the program prints and how it ends.
#[derive(Debug, PartialEq)]
pub struct Answer {
    pub stdout: Vec<u8>,
    /// Lines in words the server reads: `rate limit`, `authentication`.
    pub stderr: String,
    pub exit: u8,
}

const RATE_LIMIT: &str = "GitHub rate limit reached";
const SIGN_IN: &str = "GitHub authentication required";
const UNAVAILABLE: &str = "GitHub unavailable";

fn failed(why: &str) -> Answer {
    Answer {
        stdout: Vec::new(),
        stderr: format!("{why}\n"),
        exit: 1,
    }
}

/// The messages of a GraphQL answer's errors; none if it is not an answer.
fn errors(body: &[u8]) -> Option<Vec<String>> {
    let value = json::decode(body).ok()?;
    let found = members(&value, &["errors"])?;
    let Some(Read::List(list)) = found[0] else {
        return Some(Vec::new());
    };
    Some(
        list.iter()
            .map(
                |error| match members(error, &["message"]).and_then(|m| m[0]) {
                    Some(Read::Text(m)) => m.replace(char::is_control, " "),
                    _ => String::new(),
                },
            )
            .collect(),
    )
}

/// What to print for GitHub's answer to a query: as `gh`, the answer itself
/// even when it holds errors, and each error on standard error. `remaining` is
/// the `x-ratelimit-remaining` header.
pub fn answer(status: u16, remaining: Option<&str>, body: &[u8]) -> Answer {
    let limited = || {
        let text = String::from_utf8_lossy(body).to_ascii_lowercase();
        remaining == Some("0") || text.contains("rate limit")
    };
    match status {
        200 => match errors(body) {
            Some(messages) => Answer {
                stdout: body.to_vec(),
                stderr: messages.iter().map(|m| format!("gh: {m}\n")).collect(),
                exit: u8::from(!messages.is_empty()),
            },
            None => failed(UNAVAILABLE),
        },
        429 => failed(RATE_LIMIT),
        403 if limited() => failed(RATE_LIMIT),
        401 | 403 => failed(SIGN_IN),
        _ => failed(UNAVAILABLE),
    }
}
