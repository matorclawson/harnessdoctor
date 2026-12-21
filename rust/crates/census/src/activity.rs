//! "What it is doing": the line a session shows of its latest reply or tool
//! call. Port of the cleaning and reading half of `activity.go`; what the line
//! may be sent for, and to whom, is the server's and stays in Go for now.

use std::fs::File;
use std::io::{Read, Seek, SeekFrom};
use std::sync::OnceLock;

use crate::parse::{self, Val};
use crate::regex::Regex;

const RUNES: usize = 120;
/// Bytes read from the end of a transcript.
pub const READ: u64 = 512 << 10;
pub const WITHHELD: &str = "(withheld: it may hold a secret)";

struct Patterns {
    terminal_codes: Regex,
    secret_line: Regex,
    secret_form: Regex,
    long_word: Regex,
    short_key: Regex,
    long_mixed: Regex,
    address: Regex,
    url_tail: Regex,
    home_path: Regex,
}

fn patterns() -> &'static Patterns {
    static P: OnceLock<Patterns> = OnceLock::new();
    P.get_or_init(|| Patterns {
        terminal_codes: Regex::new("\x1b(\\[[0-?]*[ -/]*[@-~]|\\][^\x07\x1b]*(\x07|\x1b\\\\)?|.)"),
        // A line that names a credential, or gives something that could be one a
        // value, is not sent at all.
        secret_line: Regex::new(r##"(?i)passw|passphrase|passcode|pass["']?\s*=\s*\S|pass["']?\s*:\s*["']?[^\s"']*\d|\bpwd\b|\bcode["']?\s*(is\b|[:=])\s*["']?\d{4,}|secret|credential|bearer\s|authorization\s*:|private[ _-]?key|recovery[ _-]?key|(recovery|pairing|login|verification|one[- ]time|auth|sign[- ]?in|device)[ _-]?code|-----BEGIN|(token|cookie|api[ _-]?key|apikey|_key|\bkey|\bpin|\botp)s?["']?\s*([:=]|\bis\b)\s*\S|[a-z][a-z0-9+.-]*://[^/\s@]*:[^/\s@]*@"##),
        secret_form: Regex::new(r"(sk-[A-Za-z0-9_-]{8,}|gh[pousr]_[A-Za-z0-9]{8,}|github_pat_[A-Za-z0-9_]{8,}|AKIA[0-9A-Z]{12,}|xox[abeoprs]-[A-Za-z0-9-]{8,}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{4,}|AIza[0-9A-Za-z_-]{20,})"),
        long_word: Regex::new(r"[A-Za-z0-9+_=-]{20,}"),
        short_key: Regex::new(r"\b[0-9a-fA-F]{16,19}\b"),
        long_mixed: Regex::new(r"[A-Za-z0-9+/_=-]{32,}"),
        address: Regex::new(r"[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}"),
        url_tail: Regex::new(r"https?://[^\s?#]*[?#]\S*"),
        home_path: Regex::new(r##"/(Users|home)/[^/\s"']+"##),
    })
}

/// Unicode category Cf, as Go's `unicode.Cf`.
fn is_format(c: char) -> bool {
    matches!(c as u32,
        0xAD | 0x600..=0x605 | 0x61C | 0x6DD | 0x70F | 0x890..=0x891 | 0x8E2 | 0x180E
        | 0x200B..=0x200F | 0x202A..=0x202E | 0x2060..=0x2064 | 0x2066..=0x206F | 0xFEFF
        | 0xFFF9..=0xFFFB | 0x110BD | 0x110CD | 0x13430..=0x1343F | 0x1BCA0..=0x1BCA3
        | 0x1D173..=0x1D17A | 0xE0001 | 0xE0020..=0xE007F)
}

fn has_both(s: &[char]) -> bool {
    s.iter().any(char::is_ascii_alphabetic) && s.iter().any(char::is_ascii_digit)
}

fn unmixed(w: &[char]) -> Option<Vec<char>> {
    (has_both(w)
        && w.iter().any(char::is_ascii_uppercase)
        && w.iter().any(char::is_ascii_lowercase))
    .then(|| vec!['…'])
}

fn masked(w: &[char]) -> Option<Vec<char>> {
    has_both(w).then(|| vec!['…'])
}

/// Makes text fit to leave the machine: the first line that says something,
/// bounded, with anything that may be a secret taken out. Cleaning a cleaned
/// line changes nothing.
pub fn activity_line(text: &str) -> String {
    let p = patterns();
    let chars: Vec<char> = text.chars().collect();
    let text: String = p
        .terminal_codes
        .replace_all(&chars, |_| Some(Vec::new()))
        .into_iter()
        .collect();
    let (mut line, mut fenced) = (String::new(), false);
    for l in text.split('\n') {
        let cleaned: String = l
            .chars()
            .filter_map(|r| {
                if r.is_whitespace() {
                    Some(' ')
                } else if r.is_control() || is_format(r) || r == '\u{fffd}' {
                    None
                } else {
                    Some(r)
                }
            })
            .collect();
        let l = cleaned
            .split(' ')
            .filter(|w| !w.is_empty())
            .collect::<Vec<_>>()
            .join(" ");
        if l.starts_with("```") {
            fenced = !fenced;
            continue;
        }
        if !fenced && l.chars().any(|r| r.is_alphanumeric()) {
            line = l;
            break;
        }
    }
    if line.is_empty() || line == WITHHELD {
        return line;
    }
    let mut c: Vec<char> = line.chars().collect();
    // Judged whole, before anything is shortened.
    if p.secret_line.is_match(&c) || p.secret_form.is_match(&c) {
        return WITHHELD.to_string();
    }
    // A query or fragment is cut from a link.
    c = p.url_tail.replace_all(&c, |m| {
        let keep = m
            .iter()
            .position(|&r| r == '?' || r == '#')
            .unwrap_or(m.len());
        Some(m[..keep].to_vec())
    });
    c = p.address.replace_all(&c, |_| Some(vec!['…']));
    c = p.home_path.replace_all(&c, |_| Some(vec!['~']));
    c = p.long_mixed.replace_all(&c, unmixed);
    c = p.short_key.replace_all(&c, masked);
    c = p.long_word.replace_all(&c, masked);
    if c.len() > RUNES {
        let cut: String = c[..RUNES - 1].iter().collect();
        return format!("{}…", cut.trim());
    }
    c.into_iter().collect()
}

/// A key of an object, as Go's decoder finds it: the exact name, else any
/// that differs only in case.
fn field<'a>(v: &'a Val, name: &str) -> &'a Val {
    if let Val::Obj(m) = v {
        if let Some(x) = m.get(name) {
            return x;
        }
        if let Some((_, x)) = m.iter().find(|(k, _)| k.eq_ignore_ascii_case(name)) {
            return x;
        }
    }
    &Val::Null
}

/// What Go's decoder leaves of a field wanted as a string: nothing, if it is
/// anything else.
fn text<'a>(v: &'a Val, name: &str) -> &'a str {
    field(v, name).str()
}

/// Whether a field is of a type the decoder takes: a missing one or null is.
fn takes(v: &Val, name: &str, ok: fn(&Val) -> bool) -> bool {
    let x = field(v, name);
    x.is_null() || ok(x)
}

fn is_text(v: &Val) -> bool {
    matches!(v, Val::Str(_))
}

fn is_object(v: &Val) -> bool {
    matches!(v, Val::Obj(_))
}

/// The decoded blocks of a content array: each one only what it says in
/// the types wanted. Anything but an array is none.
fn blocks(content: &Val) -> &[Val] {
    match content {
        Val::Arr(a) => a,
        _ => &[],
    }
}

/// What one transcript entry says the session did. Only the harness's own
/// replies and tool calls count: never a prompt, a tool's output, reasoning, or
/// the command a tool was given.
pub fn entry_activity(entry: &[u8], cli: &str) -> String {
    let Some(v) = parse::parse(entry) else {
        return String::new();
    };
    if v.is_null() {
        return String::new();
    }
    let message = field(&v, "message");
    let payload = field(&v, "payload");
    // A field of the wrong type makes the whole entry undecodable.
    let sound = is_object(&v)
        && takes(&v, "type", is_text)
        && takes(&v, "isSidechain", |x| matches!(x, Val::Bool(_)))
        && takes(&v, "message", is_object)
        && takes(&v, "payload", is_object)
        && takes(message, "model", is_text)
        && ["type", "role", "name", "message"]
            .iter()
            .all(|k| takes(payload, k, is_text));
    if !sound {
        return String::new();
    }
    let typ = text(&v, "type");
    match cli {
        "Claude Code" => {
            if typ != "assistant"
                || field(&v, "isSidechain").bool()
                || text(message, "model") == "<synthetic>"
            {
                return String::new();
            }
            for b in blocks(field(message, "content")).iter().rev() {
                match text(b, "type") {
                    "text" => {
                        let line = activity_line(text(b, "text"));
                        if !line.is_empty() {
                            return line;
                        }
                    }
                    "tool_use" => {
                        let what = field(field(b, "input"), "description").str();
                        let name = text(b, "name");
                        return if what.is_empty() {
                            activity_line(&format!("Using {name}"))
                        } else {
                            activity_line(&format!("{name}: {what}"))
                        };
                    }
                    _ => {}
                }
            }
        }
        "Codex" if typ == "event_msg" && text(payload, "type") == "agent_message" => {
            return activity_line(text(payload, "message"));
        }
        "Codex" if typ == "response_item" => match text(payload, "type") {
            "message" => {
                if text(payload, "role") != "assistant" {
                    return String::new();
                }
                for b in blocks(field(payload, "content")).iter().rev() {
                    let line = activity_line(text(b, "text"));
                    if text(b, "type") == "output_text" && !line.is_empty() {
                        return line;
                    }
                }
            }
            "function_call" | "custom_tool_call" => {
                let name = text(payload, "name");
                if !name.is_empty() {
                    return activity_line(&format!("Using {name}"));
                }
            }
            "local_shell_call" => return "Running a command".to_string(),
            _ => {}
        },
        _ => {}
    }
    String::new()
}

/// Reads a transcript backwards from its end to the latest entry that says
/// what the session did.
pub fn latest_activity(f: &mut File, cli: &str) -> String {
    let Ok(meta) = f.metadata() else {
        return String::new();
    };
    if !meta.is_file() {
        return String::new();
    }
    let size = meta.len();
    let from = size.saturating_sub(READ);
    let mut b = vec![0; (size - from) as usize];
    if f.seek(SeekFrom::Start(from)).is_err() || f.read_exact(&mut b).is_err() {
        return String::new();
    }
    // An entry is a whole line: the last one may still be being written, and the
    // first read may be the end of one.
    let mut end = b.iter().rposition(|&c| c == b'\n');
    while let Some(e) = end {
        let start = b[..e].iter().rposition(|&c| c == b'\n');
        if start.is_none() && from > 0 {
            break;
        }
        let line = entry_activity(&b[start.map_or(0, |s| s + 1)..e], cli);
        if !line.is_empty() {
            return line;
        }
        end = start;
    }
    String::new()
}
