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
    let query = query.strip_prefix("query=")?;
    let owner = owner.strip_prefix("owner=").filter(|o| name(o, b"-_"))?;
    // Only the two reads the server makes, each with the variables it has.
    let repository = more.is_some_and(|m| m.starts_with("repo="));
    let known = if repository {
        reads_repository(query)
    } else {
        query == OWNER_QUERY
    };
    if !known {
        return None;
    }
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

// The server's two reads, as `github.go` and `repository.go` write them. The
// shared cases carry them too, and a Go test compares the cases with what the
// server passes, so a change there fails until it is made here.
const OWNER_QUERY: &str = r#"query($owner:String!,$after:String){rateLimit{remaining resetAt} repositoryOwner(login:$owner){repositories(first:20,after:$after,ownerAffiliations:OWNER,orderBy:{field:PUSHED_AT,direction:DESC}){pageInfo{hasNextPage endCursor} nodes{nameWithOwner isArchived isFork isPrivate pushedAt
defaultBranchRef{target{... on Commit{statusCheckRollup{state}}}}
open:pullRequests(first:10,states:OPEN,orderBy:{field:UPDATED_AT,direction:DESC}){totalCount nodes{number title isDraft updatedAt commits(last:1){nodes{commit{statusCheckRollup{state}}}}}}
aged:pullRequests(first:100,states:OPEN,orderBy:{field:CREATED_AT,direction:ASC}){nodes{createdAt updatedAt commits(last:1){nodes{commit{committedDate}}}}}
merged:pullRequests(first:5,states:MERGED,orderBy:{field:UPDATED_AT,direction:DESC}){nodes{number mergedAt}}}}}}"#;
const REPOSITORY_START: &str = r#"query($owner:String!,$repo:String!){repository(owner:$owner,name:$repo){
 pushedAt isArchived isPrivate
 refs(refPrefix:"refs/heads/",first:1){totalCount}
 all:pullRequests(first:1,orderBy:{field:CREATED_AT,direction:DESC}){totalCount nodes{number state createdAt updatedAt}}
 open:pullRequests(first:1,states:OPEN,orderBy:{field:CREATED_AT,direction:ASC}){totalCount nodes{number state createdAt updatedAt}}
 merged:pullRequests(first:50,states:MERGED,orderBy:{field:UPDATED_AT,direction:DESC}){totalCount nodes{createdAt mergedAt}}
 defaultBranchRef{name target{... on Commit{oid committedDate}}}
 "#;
const BRANCH_START: &str = r#":ref(qualifiedName:"refs/heads/"#;
const BRANCH_END: &str = r#"){associatedPullRequests(first:1,states:[OPEN],orderBy:{field:CREATED_AT,direction:DESC}){nodes{number state createdAt updatedAt headRefName headRepository{nameWithOwner}}}}
"#;
const REPOSITORY_END: &str = "\n}}";

/// What follows a string's closing quote, given what follows its opening one.
fn after_string(mut rest: &str) -> Option<&str> {
    loop {
        let at = rest.find(['"', '\\', '\n', '\r'])?;
        match rest.as_bytes()[at] {
            b'"' => return Some(&rest[at + 1..]),
            b'\\' => {
                let escaped = rest[at + 1..].chars().next()?;
                rest = &rest[at + 1 + escaped.len_utf8()..];
            }
            _ => return None,
        }
    }
}

/// Whether `document` is the server's read of one repository: its own text, with
/// one field for each branch asked about. Only the branch names vary.
fn reads_repository(document: &str) -> bool {
    let Some(mut rest) = document.strip_prefix(REPOSITORY_START) else {
        return false;
    };
    let mut branch = 0;
    while rest != REPOSITORY_END {
        let start = format!("b{branch}{BRANCH_START}");
        let next = rest
            .strip_prefix(start.as_str())
            .and_then(after_string)
            .and_then(|after| after.strip_prefix(BRANCH_END));
        let Some(next) = next else {
            return false;
        };
        (rest, branch) = (next, branch + 1);
    }
    true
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
