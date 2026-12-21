//! Which transcript each row of a machine shows, from the tmux panes, the
//! process table, what processes hold open and when they began. Port of
//! `candidates`, `findLogs`, `logOf`, `unshared` and the agy lookups of
//! `logs.go` and `agy.go`.

use std::collections::BTreeMap;
use std::os::unix::fs::MetadataExt;
use std::path::{Path, PathBuf};

use crate::facts::model_name;
use crate::logs::{claude_log, codex_config, only_rollout, open_transcript, FileId, Transcript};
use crate::{cli, listener_seat, take_census, Harness, Pane, Process, Tree};

/// A row of the collector's inventory, as far as finding its transcript goes.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Target {
    pub id: String,
    pub host: String,
    pub cli: String,
    pub pane: String,
    pub session: String,
    pub name: String,
    /// A transcript set by hand; empty if none.
    pub log: PathBuf,
    /// The tmux server it was last found on.
    pub server: String,
    /// Added by following tmux; leaves with it.
    pub followed: bool,
    /// The rest of a row's fields, which finding a transcript does not read but
    /// which a row is compared by: an edit to any of them is an edit to the row.
    pub process_name: String,
    pub checkout: String,
    pub window: i64,
    pub discovered: bool,
    pub chart_folder: String,
    pub chart_only: bool,
    pub chart_product: String,
    pub root: bool,
}

/// A pane of one sweep.
#[derive(Clone, Debug, Default)]
pub struct SampledPane {
    pub pid: i64,
    pub dead: bool,
    pub sessions: Vec<String>,
    /// The pane's current directory, as the bytes tmux gave.
    pub path: Vec<u8>,
    /// tmux's own time of the last output, or zero.
    pub activity: i64,
}

/// Where a row's session was found in one sweep: a pane, or why none.
#[derive(Clone, Debug, Default)]
pub struct Placement {
    pub pane: String,
    pub rule: String,
    pub session: String,
    pub server: String,
}

#[derive(Clone, Debug, Default)]
pub struct Sample {
    pub panes: BTreeMap<String, SampledPane>,
    /// By row, the harness found running for a harness row.
    pub running: BTreeMap<String, String>,
    /// By row; a row with no entry is looked for where it was recorded.
    pub places: BTreeMap<String, Placement>,
    /// Which tmux server was listed.
    pub server: String,
    /// Seats with a mail listener.
    pub listening: std::collections::BTreeSet<String>,
    /// Panes of harness rows that hold only shells.
    pub exited: std::collections::BTreeSet<String>,
    /// Seats whose mail listener has a harness running.
    pub headless: std::collections::BTreeSet<String>,
    /// The process table was needed and could not be read.
    pub blind: bool,
    /// tmux answered the sweep.
    pub available: bool,
}

/// What the machine can be asked: when processes began (Unix seconds; a process
/// not listed has no readable start) and which files processes hold open.
/// The files processes hold open, by process number.
pub type Held = BTreeMap<i64, Vec<PathBuf>>;

pub struct Machine<'a> {
    pub starts: &'a dyn Fn(&[i64]) -> BTreeMap<i64, i64>,
    pub open: &'a dyn Fn(&[i64]) -> Held,
    /// The real user id of the account that runs the collector.
    pub uid: u32,
}

/// The tmux session a hand-registered row belongs to.
pub(crate) fn session_name(t: &Target) -> &str {
    [&t.session, &t.name, &t.id]
        .into_iter()
        .find(|s| !s.is_empty())
        .map_or("", |s| s.as_str())
}

impl Sample {
    /// Where a row's session was found, or nowhere ("").
    pub(crate) fn pane<'a>(&'a self, t: &'a Target) -> &'a str {
        self.places.get(&t.id).map_or(&t.pane, |p| &p.pane)
    }

    fn placed(&self, t: &Target) -> bool {
        self.places.get(&t.id).is_none_or(|p| p.rule.is_empty())
    }

    /// A row as it runs now.
    fn live(&self, t: &Target) -> Target {
        let mut t = t.clone();
        if let Some(c) = self.running.get(&t.id).filter(|c| !c.is_empty()) {
            if *c != t.cli {
                t.cli = c.clone();
                t.log = PathBuf::new();
            }
        }
        t
    }

    /// The panes as the census takes them.
    pub(crate) fn census_panes(&self) -> Vec<Pane> {
        self.panes
            .iter()
            .map(|(id, p)| Pane {
                session: p.sessions.first().cloned().unwrap_or_default().into_bytes(),
                pane: id.clone().into_bytes(),
                pid: p.pid,
                dead: p.dead,
                socket: Vec::new(),
            })
            .collect()
    }
}

/// The processes that could be running a row's session: the topmost harness of
/// its kind in its pane, or, with none there, the run its seat's mail listener
/// started outside every pane.
fn candidates(
    t: &Target,
    sample: &Sample,
    tree: &Tree,
    headless: &[Harness],
) -> Vec<(String, i64)> {
    let mut found = Vec::new();
    if let Some(p) = sample
        .panes
        .get(sample.pane(t))
        .filter(|p| !p.dead && sample.placed(t))
    {
        let own: Vec<&[u8]> = [t.id.as_str(), session_name(t)]
            .into_iter()
            .chain(p.sessions.iter().map(String::as_str))
            .map(str::as_bytes)
            .collect();
        let mut seen = std::collections::BTreeSet::new();
        let mut queue = std::collections::VecDeque::from([p.pid]);
        while let Some(id) = queue.pop_front() {
            let Some(&v) = tree.by_pid.get(&id) else {
                continue;
            };
            let other_listener = listener_seat(v).is_some_and(|seat| !own.contains(&seat));
            if seen.contains(&id) || other_listener {
                continue;
            }
            seen.insert(id);
            if let Some(c) = cli(v).filter(|c| *c == t.cli && !v.foreign) {
                found.push((c.to_string(), id));
                continue;
            }
            queue.extend(tree.children.get(&id).into_iter().flatten().map(|c| c.pid));
        }
    }
    if found.is_empty() {
        for h in headless {
            if h.seat == session_name(t).as_bytes() && (h.cli == t.cli || t.cli == "none") {
                found.push((h.cli.to_string(), h.pid));
            }
        }
    }
    found
}

/// The log an agy process holds open, and the home it lies in. Of several the
/// latest by name wins; no other file the process holds is looked at.
fn agy_log(files: &[PathBuf]) -> (PathBuf, PathBuf) {
    use std::os::unix::ffi::OsStrExt;
    const MID: &[u8] = b"/.gemini/antigravity-cli/log/";
    let (mut home, mut log): (PathBuf, PathBuf) = (PathBuf::new(), PathBuf::new());
    for f in files {
        let b = f.as_os_str().as_bytes();
        let Some(at) = b.windows(MID.len()).rposition(|w| w == MID) else {
            continue;
        };
        let (prefix, name) = (&b[..at], &b[at + MID.len()..]);
        let digits = name
            .strip_prefix(b"cli-")
            .and_then(|n| n.strip_suffix(b".log"))
            .is_some_and(|d| !d.is_empty() && d.iter().all(|c| c.is_ascii_digit() || *c == b'_'));
        let home_ok = prefix.len() >= 2 && prefix[0] == b'/' && !prefix.contains(&b'\n');
        if digits && home_ok && f.as_os_str().as_bytes() > log.as_os_str().as_bytes() {
            home = PathBuf::from(std::ffi::OsStr::from_bytes(prefix));
            log = f.clone();
        }
    }
    (home, log)
}

/// The value of `--model` in a process's arguments.
fn agy_model(args: &[Vec<u8>]) -> String {
    for (i, a) in args.iter().enumerate() {
        if let Some(v) = a.strip_prefix(b"--model=") {
            return model_name(&String::from_utf8_lossy(v)).to_string();
        }
        if a == b"--model" && i + 1 < args.len() {
            return model_name(&String::from_utf8_lossy(&args[i + 1])).to_string();
        }
    }
    String::new()
}

/// The transcript of one harness process, given when processes began and what
/// those of Codex hold open.
fn log_of(
    home: &Path,
    cli: &str,
    pid: i64,
    began: &BTreeMap<i64, i64>,
    open: &Held,
    uid: u32,
) -> Transcript {
    let mut t = Transcript {
        cli: cli.to_string(),
        home: home.to_path_buf(),
        ..Transcript::default()
    };
    let start = began.get(&pid).copied();
    if let Some(s) = start {
        t.started = s;
    }
    match (cli, start) {
        ("Claude Code", Some(s)) => {
            if let Some((path, config)) = claude_log(home, pid, s, uid) {
                t.path = path;
                t.config = config;
            }
        }
        ("Claude Code", None) => t.unknown = true,
        ("Codex", _) => {
            let held = open.get(&pid).map(Vec::as_slice).unwrap_or_default();
            if let Some(path) = only_rollout(home, held) {
                t.config = codex_config(home, &path);
                t.path = path;
            }
        }
        _ => {}
    }
    t
}

fn identity(path: &Path) -> Option<FileId> {
    let m = std::fs::metadata(path).ok()?;
    Some(FileId {
        device: m.dev(),
        inode: m.ino(),
    })
}

/// Drops every transcript that more than one row would show, however each came
/// by it: the file is told by what it is, not by the path to it. A configured
/// log keeps its file.
fn unshared(
    found: BTreeMap<String, Transcript>,
    seats: &[Target],
    uid: u32,
) -> BTreeMap<String, Transcript> {
    let mut rows: BTreeMap<FileId, u32> = BTreeMap::new();
    for t in seats.iter().filter(|t| !t.log.as_os_str().is_empty()) {
        if let Some(v) = identity(&t.log) {
            *rows.entry(v).or_default() += 2; // taken: no found row may have it
        }
    }
    let mut files = BTreeMap::new();
    for (id, t) in &found {
        let Some(f) = open_transcript(t, uid) else {
            continue;
        };
        let Ok(m) = f.metadata() else {
            continue;
        };
        let v = FileId {
            device: m.dev(),
            inode: m.ino(),
        };
        files.insert(id.clone(), v);
        *rows.entry(v).or_default() += 1;
    }
    found
        .into_iter()
        .filter_map(|(id, mut t)| {
            let v = *files.get(&id)?;
            (rows[&v] <= 1).then(|| {
                t.file = Some(v);
                (id, t)
            })
        })
        .collect()
}

/// The transcript of each row that has exactly one runner to ask, and that no
/// other row has. Nothing is kept from an earlier look. `table` is `None` when
/// the process table could not be read.
pub fn find_logs(
    home: &Path,
    find: bool,
    seats: &[Target],
    sample: &Sample,
    table: Option<&[Process]>,
    machine: &Machine,
) -> BTreeMap<String, Transcript> {
    let mut out = BTreeMap::new();
    if !find {
        return out;
    }
    let Some(table) = table else {
        // Without the process table nothing is known of any row's transcript.
        for t in seats.iter().filter(|t| t.log.as_os_str().is_empty()) {
            out.insert(
                t.id.clone(),
                Transcript {
                    unknown: true,
                    ..Transcript::default()
                },
            );
        }
        return out;
    };
    let tree = Tree::of(table);
    let headless = take_census(table, &sample.census_panes()).headless;
    let mut rows: BTreeMap<String, (String, i64)> = BTreeMap::new();
    let mut asking: BTreeMap<i64, u32> = BTreeMap::new();
    for t in seats {
        let t = sample.live(t);
        let r = candidates(&t, sample, &tree, &headless);
        if t.log.as_os_str().is_empty() && r.len() == 1 {
            *asking.entry(r[0].1).or_default() += 1;
            rows.insert(t.id.clone(), r[0].clone());
        }
    }
    rows.retain(|_, (_, pid)| asking[pid] <= 1);
    let pids: Vec<i64> = rows.values().map(|(_, pid)| *pid).collect();
    if pids.is_empty() {
        return out;
    }
    let held: Vec<i64> = rows
        .values()
        .filter(|(c, _)| c == "Codex" || c == "agy")
        .map(|(_, pid)| *pid)
        .collect();
    let began = (machine.starts)(&pids);
    let open = if held.is_empty() {
        BTreeMap::new()
    } else {
        (machine.open)(&held)
    };
    let (mut found, mut unknown, mut pathless) = (BTreeMap::new(), Vec::new(), BTreeMap::new());
    for (id, (c, pid)) in &rows {
        if c == "agy" {
            let files = open.get(pid).map(Vec::as_slice).unwrap_or_default();
            let (agy_home, log) = agy_log(files);
            let args = tree
                .by_pid
                .get(pid)
                .map(|p| p.args.as_slice())
                .unwrap_or_default();
            let t = Transcript {
                cli: "agy".into(),
                path: log,
                home: agy_home,
                model: agy_model(args),
                // A process whose start is unknown has the zero time's second.
                started: began.get(pid).copied().unwrap_or(-62_135_596_800),
                ..Transcript::default()
            };
            if t.path.as_os_str().is_empty() {
                pathless.insert(id.clone(), t);
            } else {
                found.insert(id.clone(), t);
            }
        } else {
            let t = log_of(home, c, *pid, &began, &open, machine.uid);
            if !t.path.as_os_str().is_empty() {
                found.insert(id.clone(), t);
            } else if t.unknown {
                unknown.push(id.clone());
            }
        }
    }
    let mut found = unshared(found, seats, machine.uid);
    // No file, so nothing to share.
    found.extend(pathless);
    for id in unknown {
        found.entry(id).or_insert(Transcript {
            unknown: true,
            ..Transcript::default()
        });
    }
    found
}
