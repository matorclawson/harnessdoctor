//! What each harness process of a census is running, read from its own records:
//! `censusFacts` of `facts.go`. The caller says when each began and what it
//! holds open; nothing is run here.
//!
//! Stricter than Go about a settings file: all of it must be one JSON value of
//! UTF-8 that gives neither name read here twice.

use std::collections::BTreeMap;
use std::io::Read as _;
use std::os::unix::fs::MetadataExt;
use std::path::{Path, PathBuf};

use crate::json::{self, Read};
use crate::tail::tail_of;
use crate::transcripts::{self, Held, Identity};
use crate::unicode::is_format;
use crate::usage::Usage;
use crate::{agy, zone};

/// The largest settings file read for its account.
const SETTINGS: u64 = 16 << 20;
const UNKNOWN: &str = "unknown";
const TRANSCRIPT: &str = "the session's own transcript";
const ARGUMENTS: &str = "the process arguments";

/// A harness process to be asked about.
pub struct Running<'a> {
    pub cli: &'a str,
    pub pid: i64,
    pub args: &'a [&'a str],
    /// When it began, in Unix seconds; none when that was not read.
    pub began: Option<i64>,
    pub open: &'a [PathBuf],
}

/// What the census says of one harness process.
#[derive(Debug, PartialEq)]
pub struct Record {
    /// Of version, model and effort.
    pub source: &'static str,
    pub version: String,
    pub model: String,
    pub effort: String,
    pub model_at: i64,
    pub model_since: i64,
    /// The model may have been in use before `model_since`.
    pub or_earlier: bool,
    pub config: String,
    pub config_email: String,
    pub started: i64,
}

impl Record {
    fn unknown(started: i64) -> Record {
        let unknown = || UNKNOWN.to_string();
        Record {
            source: UNKNOWN,
            version: unknown(),
            model: unknown(),
            effort: unknown(),
            model_at: 0,
            model_since: 0,
            or_earlier: false,
            config: unknown(),
            config_email: unknown(),
            started,
        }
    }
}

fn identity(path: &Path) -> Option<Identity> {
    std::fs::metadata(path).ok().map(|m| (m.dev(), m.ino()))
}

/// `dir` under `home`, written from `~`, if it may be sent.
fn from_home(home: &Path, dir: &Path) -> Option<String> {
    let rest = dir
        .strip_prefix(home)
        .ok()?
        .to_str()
        .filter(|r| !r.is_empty())?;
    let written = format!("~/{rest}");
    let plain = !written.chars().any(|c| c.is_control() || is_format(c));
    (written.len() <= 1024 && plain).then_some(written)
}

fn email_name(value: &str) -> bool {
    value.split_once('@').is_some_and(|(user, host)| {
        let plain = |s: &str, also: &str| {
            s.bytes()
                .all(|b| b.is_ascii_alphanumeric() || also.as_bytes().contains(&b))
        };
        (1..=64).contains(&user.len())
            && (1..=190).contains(&host.len())
            && plain(user, "._%+-")
            && plain(host, ".-")
    })
}

/// The address in a settings file. Only that one value is used.
fn signed_in(settings: &[u8]) -> Option<String> {
    let value = json::decode(settings).ok()?;
    let account = json::fields(&value, &["oauthAccount"]).ok()?[0]?;
    match json::fields(account, &["emailAddress"]).ok()?[0]? {
        Read::Text(email) if email_name(email) => Some(email.clone()),
        _ => None,
    }
}

/// The login email now in the settings of a Claude Code folder, which Claude
/// Code keeps in it, or beside the usual one. Credential files are never opened.
fn claude_email(home: &Path, dir: &Path, account: u32) -> Option<String> {
    let mut path = dir.join(".claude.json");
    if dir == home.join(".claude") {
        let beside = home.join(".claude.json");
        let there = |p: &Path| std::fs::symlink_metadata(p).is_ok();
        match (there(&path), there(&beside)) {
            (true, true) => return None,
            (false, _) => path = beside,
            _ => {}
        }
    }
    let (file, meta) = agy::open_own(&path, account)?;
    if meta.len() > SETTINGS {
        return None;
    }
    let mut text = Vec::new();
    file.take(SETTINGS).read_to_end(&mut text).ok()?;
    signed_in(&text)
}

/// The log an `agy` process holds open.
fn agy_log(open: &[PathBuf]) -> Option<&Path> {
    let names: Vec<&str> = open.iter().filter_map(|p| p.to_str()).collect();
    agy::log(&names).map(|(_, log)| Path::new(log))
}

fn agy_record(record: &mut Record, args: &[&str], log: Option<&Path>, emails: bool, account: u32) {
    let model = agy::model(args);
    if !model.is_empty() {
        (record.source, record.model) = (ARGUMENTS, model.into());
    }
    if !emails {
        record.config_email = "not asked".into();
        return;
    }
    let Some(contents) = log.and_then(|log| agy::contents(log, account)) else {
        return;
    };
    // The address does not depend on the times, which only a quota needs.
    let zone = zone::Zone::local();
    let read = agy::read(&contents.text, 2000, contents.modified, 0, |s| zone.unix(s));
    if !read.email.is_empty() {
        record.config_email = read.email;
    }
}

/// What each process is running, in the order given. `account` is the user id
/// that a file read here must belong to.
pub fn facts(home: &Path, running: &[Running], emails: bool, account: u32) -> Vec<Record> {
    let found: Vec<_> = running
        .iter()
        .map(|r| transcripts::of(home, r.cli, r.pid, r.began, r.open, account))
        .collect();
    let files: Vec<Option<Identity>> = found
        .iter()
        .map(|t| Some(&t.path).filter(|p| !p.as_os_str().is_empty()))
        .map(|p| p.and_then(|p| identity(p)))
        .collect();
    let logs: Vec<Option<Identity>> = running
        .iter()
        .map(|r| Some(r).filter(|r| r.cli == "agy"))
        .map(|r| r.and_then(|r| agy_log(r.open)).and_then(identity))
        .collect();
    let holders = |of: &[Option<Identity>]| {
        let mut held: BTreeMap<Identity, usize> = BTreeMap::new();
        for file in of.iter().flatten() {
            *held.entry(*file).or_default() += 1;
        }
        held
    };
    let (held, logs_held) = (holders(&files), holders(&logs));
    running
        .iter()
        .zip(found)
        .enumerate()
        .map(|(i, (r, t))| {
            let mut record = Record::unknown(t.started);
            if r.cli == "agy" {
                let shared = logs[i].is_some_and(|log| logs_held[&log] > 1);
                let log = agy_log(r.open).filter(|_| !shared);
                agy_record(&mut record, r.args, log, emails, account);
                return record;
            }
            if let Some(config) = from_home(home, &t.config) {
                record.config = config;
            }
            if r.cli == "Claude Code" {
                if !emails {
                    record.config_email = "not asked".into();
                } else if !t.config.as_os_str().is_empty() {
                    if let Some(email) = claude_email(home, &t.config, account) {
                        record.config_email = email;
                    }
                }
            }
            if !files[i].is_some_and(|file| held[&file] == 1) {
                return record;
            }
            let held = Held {
                cli: r.cli,
                home,
                path: &t.path,
            };
            let Some((file, _)) = transcripts::open(&held, None, account) else {
                return record;
            };
            let mut window = 0;
            let (u, read) = tail_of(file, r.cli, Usage::default(), &mut window);
            if read.is_err() {
                return record;
            }
            let known = |v: String| {
                if v.is_empty() {
                    UNKNOWN.to_string()
                } else {
                    v
                }
            };
            record.source = TRANSCRIPT;
            (record.version, record.model, record.effort) =
                (known(u.version), known(u.model), known(u.effort));
            (record.model_at, record.model_since, record.or_earlier) =
                (u.model_at, u.model_since, u.model_open);
            record
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::signed_in;

    /// Where the port is stricter than Go, which the shared cases cannot hold.
    #[test]
    fn a_settings_file_that_is_not_one_plain_value_names_no_address() {
        let account = r#""oauthAccount":{"emailAddress":"a@example.test"}"#;
        let read = |text: String| signed_in(text.as_bytes());
        assert_eq!(
            read(format!("{{{account}}}")).as_deref(),
            Some("a@example.test")
        );
        for text in [
            format!("{{{account}}} {{}}"),
            format!("{{{account},{account}}}"),
            r#"{"oauthAccount":{"emailAddress":"a@example.test","emailAddress":"b@example.test"}}"#
                .to_string(),
        ] {
            assert_eq!(read(text.clone()), None, "{text}");
        }
    }
}
