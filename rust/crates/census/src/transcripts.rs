//! Which transcript a harness process writes: `logOf` of `logs.go`. Claude Code
//! records the session of each of its processes, and Codex holds its rollout
//! open. An `agy` process is read by [`crate::agy`].
//!
//! Stricter than Go about a session record: it must be one JSON value of UTF-8
//! that gives none of the three names read here twice. The home folder is a path, where Go reads any
//! pattern characters in it as a pattern.

use std::collections::BTreeMap;
use std::fs::{self, File};
use std::io::Read as _;
use std::os::unix::fs::MetadataExt;
use std::path::{Path, PathBuf};

use crate::json::{self, Read};

/// How much of a session record is read.
const RECORD: u64 = 1 << 16;

#[derive(Debug, Default, PartialEq)]
pub struct Transcript {
    /// Empty when none was told.
    pub path: PathBuf,
    /// The folder its harness is configured from, empty when not told.
    pub config: PathBuf,
    /// When the process began, in Unix seconds, 0 when not read.
    pub started: i64,
    /// The lookup could not be made, as against made and finding nothing.
    pub unknown: bool,
}

/// The transcript of the process `pid` running `cli`. `began` is when it began,
/// in Unix seconds, `open` the files it holds open, and `account` the user id
/// that a file read here must belong to.
pub fn of(
    home: &Path,
    cli: &str,
    pid: i64,
    began: Option<i64>,
    open: &[PathBuf],
    account: u32,
) -> Transcript {
    let mut t = Transcript {
        started: began.unwrap_or(0),
        ..Default::default()
    };
    match (cli, began) {
        ("Claude Code", Some(began)) => {
            if let Some((path, config)) = claude(home, pid, began, account) {
                (t.path, t.config) = (path, config);
            }
        }
        ("Claude Code", None) => t.unknown = true,
        ("Codex", _) => {
            let stores = codex_stores(home);
            if let Some(path) = rollout(&stores, open) {
                t.config = codex_config(&stores, path).unwrap_or_default();
                t.path = path.to_path_buf();
            }
        }
        _ => {}
    }
    t
}

/// What is in `dir` under a name `wanted` accepts.
fn entries(dir: &Path, wanted: impl Fn(&[u8]) -> bool) -> Vec<PathBuf> {
    let Ok(listing) = fs::read_dir(dir) else {
        return Vec::new();
    };
    listing
        .flatten()
        .filter(|e| wanted(e.file_name().as_encoded_bytes()))
        .map(|e| e.path())
        .collect()
}

/// The usual folder of a harness, and further ones beside it and one below.
fn folders(home: &Path, usual: &str) -> (PathBuf, Vec<PathBuf>) {
    let prefix = format!("{usual}-");
    let mut further = entries(home, |name| name.starts_with(prefix.as_bytes()));
    let below: Vec<PathBuf> = further
        .iter()
        .flat_map(|dir| entries(dir, |_| true))
        .collect();
    further.extend(below);
    (home.join(usual), further)
}

fn codex_stores(home: &Path) -> Vec<PathBuf> {
    let (usual, further) = folders(home, ".codex");
    let mut stores = vec![usual.join("sessions")];
    // Listed, as Go's pattern does: asking for the name would also find
    // `Sessions` on a file system that ignores case.
    stores.extend(
        further
            .iter()
            .flat_map(|dir| entries(dir, |name| name == b"sessions")),
    );
    stores
}

/// Whether `path` is a regular file, no link, that lies under `dir` with every
/// link on the way followed.
fn within(path: &Path, dir: &Path) -> bool {
    if !fs::symlink_metadata(path).is_ok_and(|m| m.is_file()) {
        return false;
    }
    let (Ok(real), Ok(root)) = (fs::canonicalize(path), fs::canonicalize(dir)) else {
        return false;
    };
    // Go asks for `root` and a slash, which nothing starts with when it is `/`.
    root.parent().is_some() && real != root && real.starts_with(&root)
}

/// The session a record names, if it is this process's: its session began no
/// earlier than the process did.
fn session(record: &[u8], pid: i64, began: i64) -> Option<String> {
    let value = json::decode(record).ok()?;
    let found = json::fields(&value, &["pid", "sessionId", "startedAt"]).ok()?;
    let number = |v: Option<&Read>| match v {
        None | Some(Read::Null) => Some(0),
        Some(Read::Number(n)) => n.parse::<i64>().ok(),
        _ => None,
    };
    let (recorded, started) = (number(found[0])?, number(found[2])?);
    let Some(Read::Text(id)) = found[1] else {
        return None;
    };
    let shaped = id.len() == 36 && id.bytes().all(|b| b.is_ascii_hexdigit() || b == b'-');
    // The record counts in milliseconds.
    let after = i128::from(started) >= i128::from(began) * 1000;
    (recorded == pid && shaped && after).then(|| id.clone())
}

fn claude(home: &Path, pid: i64, began: i64, account: u32) -> Option<(PathBuf, PathBuf)> {
    let (usual, further) = folders(home, ".claude");
    let dirs: Vec<PathBuf> = std::iter::once(usual).chain(further).collect();
    let stores: Vec<PathBuf> = dirs.iter().map(|dir| dir.join("projects")).collect();
    let (mut records, mut config, mut found) = (0, PathBuf::new(), Vec::new());
    for dir in &dirs {
        let record = dir.join("sessions").join(format!("{pid}.json"));
        let Some((file, _)) = crate::agy::open_own(&record, account) else {
            continue;
        };
        let mut text = Vec::new();
        if file.take(RECORD).read_to_end(&mut text).is_err() {
            continue;
        }
        let Some(id) = session(&text, pid, began) else {
            continue;
        };
        records += 1;
        config.clone_from(dir);
        // By name as listed: a file system that ignores case does not.
        let name = format!("{id}.jsonl");
        for project in entries(&dir.join("projects"), |_| true) {
            found.extend(
                entries(&project, |n| n == name.as_bytes())
                    .into_iter()
                    .filter(|path| stores.iter().any(|store| within(path, store))),
            );
        }
    }
    match (records, found.pop(), found.is_empty()) {
        (1, Some(path), true) => Some((path, config)),
        _ => None,
    }
}

/// The one rollout in a Codex store among the files held open.
fn rollout<'a>(stores: &[PathBuf], open: &'a [PathBuf]) -> Option<&'a Path> {
    let mut found: Option<&Path> = None;
    for path in open {
        let named = path.file_name().is_some_and(|name| {
            let name = name.as_encoded_bytes();
            name.starts_with(b"rollout-") && name.ends_with(b".jsonl")
        });
        if !named || !stores.iter().any(|store| within(path, store)) {
            continue;
        }
        if found.is_some_and(|other| other.as_os_str() != path.as_os_str()) {
            return None;
        }
        found = Some(path);
    }
    found
}

/// The folder whose store holds a rollout, or none where more than one does.
fn codex_config(stores: &[PathBuf], path: &Path) -> Option<PathBuf> {
    let mut holding = stores.iter().filter(|store| within(path, store));
    let first = holding.next()?;
    match holding.next() {
        Some(_) => None,
        None => first.parent().map(Path::to_path_buf),
    }
}

/// A file told by what it is: its device and inode.
pub type Identity = (u64, u64);

/// A transcript found for a row, whose format it is, and whose account's stores
/// it was found in.
pub struct Held<'a> {
    pub cli: &'a str,
    pub home: &'a Path,
    pub path: &'a Path,
}

fn stores(cli: &str, home: &Path) -> Vec<PathBuf> {
    match cli {
        "Claude Code" => {
            let (usual, further) = folders(home, ".claude");
            std::iter::once(usual)
                .chain(further)
                .map(|dir| dir.join("projects"))
                .collect()
        }
        "Codex" => codex_stores(home),
        "agy" => vec![home.join(".gemini/antigravity-cli/log")],
        _ => Vec::new(),
    }
}

/// Opens a found transcript, checking that the file now open is the one that
/// lies in a store, since a folder on the way can have changed since it was
/// found. With `told`, it must also be that file: `openTranscript`.
pub fn open(held: &Held, told: Option<Identity>, account: u32) -> Option<(File, Identity)> {
    let (file, opened) = crate::agy::open_own(held.path, account)?;
    let real = fs::canonicalize(held.path).ok()?;
    let stored = stores(held.cli, held.home)
        .iter()
        .any(|store| within(&real, store));
    let there = fs::symlink_metadata(&real).ok()?;
    let now = (opened.dev(), opened.ino());
    let same = (there.dev(), there.ino()) == now && told.is_none_or(|told| told == now);
    (stored && same).then_some((file, now))
}

/// The rows of `found` whose transcript no other row would show, however each
/// came by it, with the file each was told to be. A `configured` log keeps its
/// file. `unshared` of `logs.go`, without the deadline that keeps a file system
/// that does not answer from holding up the caller.
pub fn unshared<'a>(
    found: &BTreeMap<&'a str, Held>,
    configured: &[PathBuf],
    account: u32,
) -> BTreeMap<&'a str, Identity> {
    let mut rows: BTreeMap<Identity, usize> = BTreeMap::new();
    for log in configured {
        if let Ok(meta) = fs::metadata(log) {
            *rows.entry((meta.dev(), meta.ino())).or_default() += 2;
        }
    }
    let files: BTreeMap<&str, Identity> = found
        .iter()
        .filter_map(|(&row, held)| Some((row, open(held, None, account)?.1)))
        .collect();
    for file in files.values() {
        *rows.entry(*file).or_default() += 1;
    }
    files
        .into_iter()
        .filter(|(_, file)| rows[file] == 1)
        .collect()
}
