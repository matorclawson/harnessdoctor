//! Finding the transcript of a session from the files an account keeps: which
//! Claude Code record and which Codex rollout belong to a process, and opening
//! one only if it still lies in a store. Port of the file-level half of
//! `logs.go`; the process and pane lookups around it are not ported.

use std::ffi::OsString;
use std::fs::{File, OpenOptions};
use std::io::Read;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{MetadataExt, OpenOptionsExt};
use std::path::{Path, PathBuf};

use crate::parse::{self, Kind, Val};

#[cfg(target_os = "macos")]
const NOFOLLOW_NONBLOCK: i32 = 0x100 | 0x4;
#[cfg(all(target_os = "linux", any(target_arch = "aarch64", target_arch = "arm")))]
const NOFOLLOW_NONBLOCK: i32 = 0x8000 | 0x800;
#[cfg(all(
    target_os = "linux",
    not(any(target_arch = "aarch64", target_arch = "arm"))
))]
const NOFOLLOW_NONBLOCK: i32 = 0x20000 | 0x800;

/// A file told apart by what it is: its device and inode.
#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub struct FileId {
    pub device: u64,
    pub inode: u64,
}

/// A transcript that was found, or what is known of a harness's run.
#[derive(Clone, Debug, Default)]
pub struct Transcript {
    pub path: PathBuf,
    pub cli: String,
    pub home: PathBuf,
    /// The file that was found, if it has been told.
    pub file: Option<FileId>,
    /// The folder its harness is configured from, if told.
    pub config: PathBuf,
    /// When the process asked about it began, in Unix seconds.
    pub started: i64,
    /// Of an agy process, from its arguments.
    pub model: String,
    /// The lookup could not be made, as against made and finding nothing.
    pub unknown: bool,
}

fn join(base: &Path, rest: &str) -> PathBuf {
    base.join(rest)
}

/// The entries of a directory whose names begin with `prefix`, by name.
fn named(dir: &Path, prefix: &str) -> Vec<PathBuf> {
    let Ok(read) = std::fs::read_dir(dir) else {
        return Vec::new();
    };
    let mut names: Vec<OsString> = read
        .filter_map(Result::ok)
        .map(|e| e.file_name())
        .filter(|n| n.as_bytes().starts_with(prefix.as_bytes()))
        .collect();
    names.sort();
    names.into_iter().map(|n| dir.join(n)).collect()
}

/// Go builds its glob patterns from the home, so a path that holds a pattern
/// character (`*`, `?`, `[`, `\`) means something else to it than itself. Where
/// the shared cases show Go finding nothing, so does this: such a path is not
/// searched by pattern. (Go may match other names there; those are not copied.)
fn is_plain(path: &Path) -> bool {
    !path
        .as_os_str()
        .as_bytes()
        .iter()
        .any(|b| b"*?[\\".contains(b))
}

fn children(dir: &Path) -> Vec<PathBuf> {
    named(dir, "")
}

/// Where an account may keep Claude Code: the usual directory, and further ones
/// beside it, as made by running with another config directory.
pub fn claude_dirs(home: &Path) -> Vec<PathBuf> {
    let mut dirs = vec![join(home, ".claude")];
    let beside = if is_plain(home) {
        named(home, ".claude-")
    } else {
        Vec::new()
    };
    dirs.extend(beside.iter().cloned());
    for d in &beside {
        dirs.extend(children(d));
    }
    dirs
}

pub fn claude_stores(home: &Path) -> Vec<PathBuf> {
    claude_dirs(home)
        .iter()
        .map(|d| d.join("projects"))
        .collect()
}

/// Where an account may keep Codex rollouts.
pub fn codex_stores(home: &Path) -> Vec<PathBuf> {
    let mut stores = vec![join(home, ".codex/sessions")];
    let beside = if is_plain(home) {
        named(home, ".codex-")
    } else {
        Vec::new()
    };
    for d in &beside {
        let s = d.join("sessions");
        if s.symlink_metadata().is_ok() {
            stores.push(s);
        }
    }
    for d in &beside {
        for c in children(d) {
            let s = c.join("sessions");
            if s.symlink_metadata().is_ok() {
                stores.push(s);
            }
        }
    }
    stores
}

pub fn stores_of(cli: &str, home: &Path) -> Vec<PathBuf> {
    match cli {
        "Claude Code" => claude_stores(home),
        "Codex" => codex_stores(home),
        "agy" => vec![join(home, ".gemini/antigravity-cli/log")],
        _ => Vec::new(),
    }
}

/// Opens a regular file of this account, never through a final link. `uid` is
/// the account's real user id.
pub fn open_own(path: &Path, uid: u32) -> Option<File> {
    let f = OpenOptions::new()
        .read(true)
        .custom_flags(NOFOLLOW_NONBLOCK)
        .open(path)
        .ok()?;
    let info = f.metadata().ok()?;
    (info.is_file() && info.uid() == uid).then_some(f)
}

/// Whether a file, with every link in it followed, is still under a directory,
/// and is itself no link.
pub fn within(path: &Path, dir: &Path) -> bool {
    if !path.symlink_metadata().is_ok_and(|m| m.is_file()) {
        return false;
    }
    let (Ok(real), Ok(root)) = (path.canonicalize(), dir.canonicalize()) else {
        return false;
    };
    let mut prefix = root.as_os_str().as_bytes().to_vec();
    prefix.push(b'/');
    real.as_os_str().as_bytes().starts_with(&prefix)
}

/// Opens a found transcript and checks that the file now open is the one that
/// lies in a store: a directory on the way can have been changed since the
/// transcript was found.
pub fn open_transcript(t: &Transcript, uid: u32) -> Option<File> {
    let f = open_own(&t.path, uid)?;
    let opened = f.metadata().ok()?;
    let real = t.path.canonicalize().ok()?;
    if !stores_of(&t.cli, &t.home).iter().any(|s| within(&real, s)) {
        return None;
    }
    let now = FileId {
        device: opened.dev(),
        inode: opened.ino(),
    };
    // Another file put at the path since it was found is not the one that was
    // told apart from other rows'.
    let there = real.symlink_metadata().ok()?;
    let same = there.dev() == opened.dev() && there.ino() == opened.ino();
    (same && t.file.is_none_or(|id| id == now)).then_some(f)
}

/// The rollout a process holds open in a Codex store. Holding several, it is
/// not told which is the session's.
pub fn only_rollout(home: &Path, open: &[PathBuf]) -> Option<PathBuf> {
    let mut found: Option<&PathBuf> = None;
    let stores = codex_stores(home);
    for path in open {
        let name = path
            .as_os_str()
            .as_bytes()
            .rsplit(|&b| b == b'/')
            .next()
            .unwrap_or_default();
        let is_rollout =
            name.len() >= 14 && name.starts_with(b"rollout-") && name.ends_with(b".jsonl");
        if !is_rollout || !stores.iter().any(|s| within(path, s)) {
            continue;
        }
        if found.is_some_and(|f| f != path) {
            return None;
        }
        found = Some(path);
    }
    found.cloned()
}

fn session_id(s: &str) -> bool {
    s.len() == 36 && s.bytes().all(|b| b.is_ascii_hexdigit() || b == b'-')
}

/// What a Claude Code session record says: process number, session and the
/// start in milliseconds, or `None` if Go's decoder would refuse it.
fn record(f: &mut File) -> Option<(i64, String, i64)> {
    let mut b = Vec::new();
    f.take(1 << 16).read_to_end(&mut b).ok()?;
    let v = parse::parse_first(&b)?;
    // Go's decoder: another type for a field is an error, a null leaves it.
    if !matches!(v, Val::Obj(_) | Val::Null) {
        return None;
    }
    let w = v.view();
    if !(w.fits("pid", Kind::Whole)
        && w.fits("sessionId", Kind::Text)
        && w.fits("startedAt", Kind::Whole))
    {
        return None;
    }
    Some((
        w.int("pid"),
        w.text("sessionId").to_string(),
        w.int("startedAt"),
    ))
}

/// The transcript of the session a Claude Code process is running, and the
/// folder it is configured from. A record is that process's only if its session
/// began after the process did (`began`, Unix seconds): an earlier process with
/// the same number leaves one that did not. Two such records, or two
/// transcripts, decide nothing.
pub fn claude_log(home: &Path, pid: i64, began: i64, uid: u32) -> Option<(PathBuf, PathBuf)> {
    let (mut found, mut records, mut config) = (Vec::new(), 0, PathBuf::new());
    // One account's directories can share projects through links.
    let stores = claude_stores(home);
    for dir in claude_dirs(home) {
        let Some(mut f) = open_own(&dir.join("sessions").join(format!("{pid}.json")), uid) else {
            continue;
        };
        let Some((rpid, session, started)) = record(&mut f) else {
            continue;
        };
        if rpid != pid || !session_id(&session) || started < began.saturating_mul(1000) {
            continue;
        }
        records += 1;
        config = dir.clone();
        let projects = if is_plain(&dir) {
            children(&dir.join("projects"))
        } else {
            Vec::new()
        };
        for project in projects {
            let path = project.join(format!("{session}.jsonl"));
            if path.symlink_metadata().is_ok() && stores.iter().any(|s| within(&path, s)) {
                found.push(path);
            }
        }
    }
    (records == 1 && found.len() == 1).then(|| (found.remove(0), config))
}

/// The folder whose session store holds a rollout, or nothing where more than
/// one does.
pub fn codex_config(home: &Path, path: &Path) -> PathBuf {
    let mut found: Vec<PathBuf> = Vec::new();
    for store in codex_stores(home) {
        if within(path, &store) {
            let dir = store.parent().map(Path::to_path_buf).unwrap_or_default();
            // Only neighbours alike are one, as `slices.Compact` has it.
            if found.last() != Some(&dir) {
                found.push(dir);
            }
        }
    }
    if found.len() == 1 {
        found.remove(0)
    } else {
        PathBuf::new()
    }
}
