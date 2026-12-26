//! What an `agy` process shows of itself: its model in the arguments, and in the
//! log it holds open, the account it signed in with and when a used-up quota
//! returns, and the latest reply in its conversation record. This is the parsing
//! and file reading of `agy.go` and `livemodel.go`. The levels `xhigh` and `max`
//! and the context window are read only here.

use std::fs::{File, OpenOptions};
use std::io::{Read as _, Seek, SeekFrom};
use std::os::unix::fs::{MetadataExt, OpenOptionsExt};
use std::path::Path;

use crate::facts::model_name;
use crate::parse::{self, Kind, Val};
use crate::usage::Usage;

/// How much of each end of a long log is read.
const PART: u64 = 256 << 10;
/// How much of the end of a conversation record is read.
const TALK: u64 = 1 << 20;
/// `agy` compacts a conversation at a little over this many input tokens, and
/// its record names no window, so context is read against this.
pub const WINDOW: i64 = 500_000;
const LEVELS: [&str; 5] = ["low", "medium", "high", "xhigh", "max"];

// `O_NOFOLLOW` and `O_NONBLOCK`, which the standard library does not name.
#[cfg(target_os = "macos")]
const OWN_FILE: i32 = 0x100 | 0x4;
#[cfg(all(target_os = "linux", target_arch = "x86_64"))]
const OWN_FILE: i32 = 0o400000 | 0o4000;
#[cfg(all(target_os = "linux", target_arch = "aarch64"))]
const OWN_FILE: i32 = 0o100000 | 0o4000;

/// A log as read from disk.
pub struct Contents {
    /// All of a short log; the start and the end of a long one.
    pub text: Vec<u8>,
    /// When it last changed, in Unix seconds.
    pub modified: i64,
}

/// Opens `path` only if it is a regular file, not a link, that `account` owns.
pub(crate) fn open_own(path: &Path, account: u32) -> Option<(File, std::fs::Metadata)> {
    let file = OpenOptions::new()
        .read(true)
        .custom_flags(OWN_FILE)
        .open(path)
        .ok()?;
    // Asked of what was opened: the path can name something else by now.
    let meta = file.metadata().ok()?;
    (meta.is_file() && meta.uid() == account).then_some((file, meta))
}

/// Reads the log at `path`, only if it is a regular file, not a link, that
/// `account` owns: `openOwn` and the reading half of `agyRead`.
pub fn contents(path: &Path, account: u32) -> Option<Contents> {
    let (mut file, meta) = open_own(path, account)?;
    // What a failed read got before it failed is still read, as in Go.
    let mut text = Vec::new();
    let part = |file: &mut File, most: u64, into: &mut Vec<u8>| {
        let _ = file.take(most).read_to_end(into);
    };
    if meta.len() <= 2 * PART {
        part(&mut file, 2 * PART, &mut text);
    } else {
        part(&mut file, PART, &mut text);
        if file.seek(SeekFrom::Start(meta.len() - PART)).is_ok() {
            part(&mut file, PART, &mut text);
        }
    }
    Some(Contents {
        text,
        modified: meta.mtime(),
    })
}

const LOG_FOLDER: &str = "/.gemini/antigravity-cli/log/cli-";

/// The log among the files a process holds open, and the home it lies in. Of
/// several the latest by name wins.
pub fn log<'a>(files: &[&'a str]) -> Option<(&'a str, &'a str)> {
    files
        .iter()
        .filter_map(|&file| {
            let at = file.rfind(LOG_FOLDER)?;
            let (home, rest) = (&file[..at], &file[at + LOG_FOLDER.len()..]);
            let stamp = rest.strip_suffix(".log")?;
            let named = !stamp.is_empty() && stamp.bytes().all(|b| b.is_ascii_digit() || b == b'_');
            let rooted = home.len() > 1 && home.starts_with('/') && !home.contains('\n');
            (named && rooted).then_some((home, file))
        })
        .max_by_key(|&(_, file)| file)
}

/// The value of `--model` in a process's arguments, empty when there is none or
/// it is not a name. The other arguments carry the seat's prompt.
pub fn model<'a>(args: &[&'a str]) -> &'a str {
    for (i, arg) in args.iter().enumerate() {
        if let Some(value) = arg.strip_prefix("--model=") {
            return model_name(value);
        }
        if *arg == "--model" {
            if let Some(value) = args.get(i + 1) {
                return model_name(value);
            }
        }
    }
    ""
}

const BRAIN: &str = "/.gemini/antigravity-cli/brain/";
const RECORD: &str = "/.system_generated/logs/transcript.jsonl";

/// The folder of the conversation a path lies in: `agyBrainPath`.
fn folder(file: &str) -> Option<&str> {
    file.rmatch_indices(BRAIN).find_map(|(at, _)| {
        let id = at + BRAIN.len();
        let end = id + 36;
        let named = file
            .as_bytes()
            .get(id..end)?
            .iter()
            .all(|&b| matches!(b, b'0'..=b'9' | b'a'..=b'f' | b'-'));
        let whole = file.len() == end || file.as_bytes()[end] == b'/';
        let rooted = at > 1 && file.starts_with('/') && !file[..at].contains('\n');
        (named && whole && rooted).then(|| &file[..end])
    })
}

/// The record of the conversation a process holds open; of several, the one
/// written last: `agyConversation`.
pub fn conversation(files: &[&str]) -> Option<String> {
    let mut best: Option<((i64, i64), String)> = None;
    for folder in files.iter().filter_map(|f| folder(f)) {
        let path = format!("{folder}{RECORD}");
        let Ok(meta) = std::fs::symlink_metadata(&path) else {
            continue;
        };
        let at = (meta.mtime(), meta.mtime_nsec());
        if meta.is_file() && best.as_ref().is_none_or(|(before, _)| at > *before) {
            best = Some((at, path));
        }
    }
    best.map(|(_, path)| path)
}

/// The latest reply in the record at `path`, read from its end: `agyTurn`.
pub fn turn(path: &Path, account: u32) -> Option<Turn> {
    let (mut file, meta) = open_own(path, account)?;
    let mut start = 0;
    if meta.len() > TALK {
        start = file.seek(SeekFrom::Start(meta.len() - TALK)).ok()?;
    }
    let mut text = Vec::new();
    let _ = file.take(TALK).read_to_end(&mut text);
    let mut stop = start as i64 + text.len() as i64;
    for line in text.rsplit(|&b| b == b'\n') {
        if let Some(mut turn) = reply(line) {
            (turn.file, turn.offset) = (meta.ino(), stop);
            return Some(turn);
        }
        stop -= line.len() as i64 + 1;
    }
    None
}

/// What one line of a record says, when it is a reply. `file` and `offset` are
/// left for the reader of the file.
pub fn reply(line: &[u8]) -> Option<Turn> {
    let v = parse::parse(line)?;
    if !matches!(v, Val::Obj(_)) {
        return None;
    }
    let root = v.view();
    let typed = [
        ("model", Kind::Text),
        ("created_at", Kind::Text),
        ("input_tokens", Kind::Whole),
        ("cache_read_tokens", Kind::Whole),
    ];
    if !typed.iter().all(|&(name, kind)| root.fits(name, kind)) {
        return None;
    }
    let tokens = root
        .int("input_tokens")
        .wrapping_add(root.int("cache_read_tokens"));
    if root.text("model").is_empty() || tokens <= 0 {
        return None;
    }
    let (at, _) = parse::rfc3339(root.text("created_at"))?;
    let mut model = model_name(root.text("model"));
    let mut effort = "";
    for level in LEVELS {
        if let Some(rest) = model.strip_suffix(level).and_then(|m| m.strip_suffix('-')) {
            (model, effort) = (rest, level);
            break;
        }
    }
    Some(Turn {
        model: model.to_string(),
        effort: effort.to_string(),
        tokens,
        at,
        ..Turn::default()
    })
}

/// The latest reply in a conversation record: what `agyTurn` returns.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Turn {
    /// Empty when the record holds no reply.
    pub model: String,
    pub effort: String,
    pub tokens: i64,
    pub at: i64,
    /// The record's inode, and where its latest reply ends.
    pub file: u64,
    pub offset: i64,
}

/// What a row of an `agy` seat shows of its process.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Shown {
    /// When the process last known to be there started, in Unix seconds; 0 when
    /// none has been known.
    pub started: i64,
    pub usage: Usage,
    /// Empty when not known or not asked for.
    pub email: String,
    /// When a used-up quota returns, in Unix seconds; 0 when it is not used up.
    pub resets: i64,
    /// The tokens its context is read against.
    pub window: i64,
}

/// Fills a row from what was read of the `agy` process it runs: `readAgy`.
/// `before` is what the row showed, `model` the one in the process arguments,
/// `turn` and `read` what the record and the log say, where they could be read.
///
/// Unlike Go, figures are only ever those of a process whose start was known.
/// A sweep that does not learn it takes nothing from the arguments, record or
/// log, which could be any process's, and keeps the figures and the start it
/// had; its account and quota are not shown. A process known to be another one
/// inherits nothing.
pub fn fill(
    before: &Shown,
    started: i64,
    model: &str,
    turn: Option<&Turn>,
    read: Option<&Read>,
    now: i64,
    emails: bool,
) -> Shown {
    let same = started != 0 && before.started == started;
    let restarted = !same && before.started != 0 && started != 0;
    let (model, turn, read) = if started == 0 {
        ("", None, None)
    } else {
        (model, turn, read)
    };
    let mut usage = if restarted {
        Usage::default()
    } else {
        before.usage.clone()
    };
    // Only a reply not read before counts: one read again must not undo what was
    // shown since. It names the model unless a later record moved past it. Times
    // are whole seconds, so the same second is not older.
    if let Some(turn) =
        turn.filter(|t| !t.model.is_empty() && (t.file != usage.file || t.offset != usage.offset))
    {
        if turn.at >= usage.model_at {
            usage.ran(&turn.model, &turn.effort, turn.at);
        }
        (usage.at, usage.tokens) = (turn.at, turn.tokens);
        (usage.file, usage.offset) = (turn.file, turn.offset);
    }
    if usage.model.is_empty() {
        usage.model = model.to_string();
    }
    // A log that cannot be read says nothing: what the same process showed
    // stands, while its quota time has not passed.
    let (email, resets) = match read {
        Some(read) => (read.email.as_str(), read.resets),
        None if same => (before.email.as_str(), before.resets),
        None => ("", 0),
    };
    Shown {
        started: if started == 0 {
            before.started
        } else {
            started
        },
        usage,
        // One set by hand outranks it.
        window: if before.window != 0 {
            before.window
        } else {
            WINDOW
        },
        email: if emails { email } else { "" }.to_string(),
        resets: if resets > now { resets } else { 0 },
    }
}

/// A moment as a log line writes it: local time, with the year of the log's
/// last change, which the line itself does not say.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Stamp {
    pub year: i64,
    pub month: u32,
    pub day: u32,
    pub hour: u32,
    pub minute: u32,
    pub second: u32,
}

#[derive(Debug, Default, PartialEq, Eq)]
pub struct Read {
    /// Empty when the log names none.
    pub email: String,
    /// When the quota returns, in Unix seconds; 0 when it is not used up.
    pub resets: i64,
}

/// What a log says. `modified` is when it last changed, in Unix seconds, and
/// `year` the local year of that. The standard library knows no time zone, so
/// the caller turns a local [`Stamp`] into Unix seconds with `unix`.
pub fn read(log: &[u8], year: i64, modified: i64, now: i64, unix: impl Fn(Stamp) -> i64) -> Read {
    let mut found = Read::default();
    for line in String::from_utf8_lossy(log).split('\n') {
        if let Some(email) = account(line) {
            found.email = email.to_string();
        }
        let (Some(after), Some(mut stamp)) = (quota(line), stamp(line, year)) else {
            continue;
        };
        // This year's, unless the calendar has no such day in it or it lies
        // after the log's last change: then it was written before New Year.
        let at = exists(stamp)
            .then(|| unix(stamp))
            .filter(|&at| at <= modified.saturating_add(24 * 3600))
            .or_else(|| {
                stamp.year -= 1;
                exists(stamp).then(|| unix(stamp))
            });
        if let Some(resets) = at.and_then(|at| at.checked_add(after)) {
            found.resets = resets;
        }
    }
    if found.resets <= now {
        found.resets = 0;
    }
    found
}

/// Go's `\s`.
fn space(c: char) -> bool {
    matches!(c, '\t' | '\n' | '\x0c' | '\r' | ' ')
}

/// The address of a sign-in line.
fn account(line: &str) -> Option<&str> {
    let value = line
        .split("applyAuthResult: email=")
        .skip(1)
        .find_map(|rest| {
            let end = rest.find(|c| space(c) || c == ',').unwrap_or(rest.len());
            (end > 0).then(|| &rest[..end])
        })?;
    let (user, host) = value.split_once('@')?;
    let fits = |part: &str, most: usize| (1..=most).contains(&part.chars().count());
    (fits(user, 64) && fits(host, 255) && !host.contains('@')).then_some(value)
}

/// `Lmmdd hh:mm:ss` at the start of a line, when it names a time of day.
fn stamp(line: &str, year: i64) -> Option<Stamp> {
    let b = line.as_bytes().get(..14)?;
    let two = |i: usize| {
        (b[i].is_ascii_digit() && b[i + 1].is_ascii_digit())
            .then(|| u32::from(b[i] - b'0') * 10 + u32::from(b[i + 1] - b'0'))
    };
    if !b"IWEF".contains(&b[0]) || b[5] != b' ' || b[8] != b':' || b[11] != b':' {
        return None;
    }
    let s = Stamp {
        year,
        month: two(1)?,
        day: two(3)?,
        hour: two(6)?,
        minute: two(9)?,
        second: two(12)?,
    };
    let clock = s.hour < 24 && s.minute < 60 && s.second < 60;
    clock.then_some(s)
}

/// Whether the calendar has this day. Go carries an impossible one into the
/// next month; here the line says nothing.
fn exists(s: Stamp) -> bool {
    let leap = s.year % 4 == 0 && (s.year % 100 != 0 || s.year % 400 == 0);
    let days = match s.month {
        2 if leap => 29,
        2 => 28,
        4 | 6 | 9 | 11 => 30,
        1..=12 => 31,
        _ => 0,
    };
    (1..=days).contains(&s.day)
}

/// The seconds until the quota returns, on a line that says it is used up and
/// gives a time. Capitals do not matter.
fn quota(line: &str) -> Option<i64> {
    let lower = line.to_ascii_lowercase();
    let said = lower.split_once("individual quota reached")?.1;
    let rest = ["reset in ", "resets in "]
        .iter()
        .filter_map(|word| said.find(word).map(|at| (at, &said[at + word.len()..])))
        .min_by_key(|&(at, _)| at)?
        .1;
    let (hours, rest) = count(rest, b'h');
    let rest = match hours {
        // What may follow the letter, so that the minutes are found after it.
        Some(_) => {
            let rest = rest.strip_prefix("our").unwrap_or(rest);
            rest.strip_prefix('s').unwrap_or(rest)
        }
        None => rest,
    };
    let (minutes, _) = count(rest.trim_start_matches(space), b'm');
    if hours.is_none() && minutes.is_none() {
        return None;
    }
    hours
        .unwrap_or(0)
        .checked_mul(3600)?
        .checked_add(minutes.unwrap_or(0).checked_mul(60)?)
}

/// A number followed by `unit`, and what follows it. A number too large to
/// hold counts as the largest, which the caller then refuses.
fn count(text: &str, unit: u8) -> (Option<i64>, &str) {
    let digits = text.len() - text.trim_start_matches(|c: char| c.is_ascii_digit()).len();
    let after = text[digits..].trim_start_matches(space);
    if digits == 0 || after.as_bytes().first() != Some(&unit) {
        return (None, text);
    }
    let value = text[..digits].parse().unwrap_or(i64::MAX);
    (Some(value), &after[1..])
}
