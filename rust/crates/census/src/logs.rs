//! Which transcript each swept row has, and what it says: the port of
//! `findLogs` of `logs.go` and of the reading `compareCommand` does with it. A
//! row has one where exactly one harness is found for it, no other row asks the
//! same process, and no other row would show the same file.
//!
//! What an `agy` log says is not read, as a comparison shows none of it. The
//! deadline that keeps a file system which does not answer from holding up a
//! collector is not ported.

use std::collections::{BTreeMap, BTreeSet, VecDeque};
use std::path::{Path, PathBuf};

use crate::follow::Entry;
use crate::inventory::Logs;
use crate::observe::Observed;
use crate::transcripts::{self, Held};
use crate::usage::Usage;
use crate::{cli, listener_seat, tail, take_census, Harness, Pane, Process, Tree};

/// What a row's transcript says.
#[derive(Debug, PartialEq)]
pub struct Figure {
    pub tokens: i64,
    /// 0 where it is not known.
    pub window: i64,
    pub path: PathBuf,
}

/// The processes that run `runs` for a row: under its pane, or else outside
/// every pane and started by its seat's listener.
fn candidates(
    e: &Entry,
    runs: &str,
    seen: &Observed,
    tree: &Tree,
    headless: &[Harness],
) -> Vec<(&'static str, i64)> {
    let session = [&e.row.session, &e.row.name]
        .into_iter()
        .find(|s| !s.is_empty())
        .unwrap_or(&e.row.id);
    let mut found = Vec::new();
    let judged = seen.rows.get(&e.row.id).filter(|j| !j.unplaced);
    if let Some(pane) = judged
        .and_then(|j| seen.panes.get(&j.pane))
        .filter(|p| !p.dead)
    {
        let own: Vec<&str> = [&e.row.id, session]
            .into_iter()
            .chain(&pane.sessions)
            .map(String::as_str)
            .collect();
        let mut walked = BTreeSet::new();
        let mut queue = VecDeque::from([pane.pid]);
        while let Some(pid) = queue.pop_front() {
            let Some(&p) = tree.by_pid.get(&pid) else {
                continue;
            };
            let anothers = listener_seat(p).is_some_and(|s| !own.iter().any(|o| o.as_bytes() == s));
            if !walked.insert(pid) || anothers {
                continue;
            }
            match cli(p).filter(|&c| c == runs && !p.foreign) {
                Some(c) => found.push((c, pid)),
                None => queue.extend(tree.children.get(&pid).into_iter().flatten().map(|c| c.pid)),
            }
        }
    }
    if found.is_empty() {
        found = headless
            .iter()
            .filter(|h| h.seat == session.as_bytes() && (h.cli == runs || runs == "none"))
            .map(|h| (h.cli, h.pid))
            .collect();
    }
    found
}

/// Whose stores are read.
pub struct Account<'a> {
    pub home: &'a Path,
    /// The user id a file read here must belong to.
    pub id: u32,
}

/// The figures of the rows of a sweep that have a transcript, by row ID. `began`
/// says when processes started, in Unix seconds, and `open` which files they
/// hold open.
pub fn figures(
    rows: &[Entry],
    seen: &Observed,
    settings: &Logs,
    processes: &[Process],
    account: &Account,
    began: impl FnOnce(&[i64]) -> BTreeMap<i64, i64>,
    open: impl FnOnce(&[i64]) -> BTreeMap<i64, Vec<PathBuf>>,
) -> BTreeMap<String, Figure> {
    if !settings.find {
        return BTreeMap::new();
    }
    let tree = Tree::of(processes);
    let panes: Vec<Pane> = seen
        .panes
        .iter()
        .map(|(id, p)| Pane {
            session: p
                .sessions
                .first()
                .map_or_else(Vec::new, |s| s.clone().into()),
            pane: id.clone().into(),
            pid: p.pid,
            dead: p.dead,
            socket: Vec::new(),
        })
        .collect();
    let headless = take_census(processes, &panes).headless;
    let mut asking: BTreeMap<i64, usize> = BTreeMap::new();
    let mut runners: BTreeMap<&str, (&'static str, i64)> = BTreeMap::new();
    for e in rows {
        let id = e.row.id.as_str();
        let runs = seen
            .rows
            .get(id)
            .map(|j| j.cli.as_str())
            .filter(|c| !c.is_empty())
            .unwrap_or(&e.cli);
        // A configured log is that of the harness the row was written for.
        if runs == e.cli && settings.configured.contains_key(id) {
            continue;
        }
        if let [one] = candidates(e, runs, seen, &tree, &headless)[..] {
            runners.insert(id, one);
            *asking.entry(one.1).or_default() += 1;
        }
    }
    runners.retain(|_, (_, pid)| asking[pid] == 1);
    if runners.is_empty() {
        return BTreeMap::new();
    }
    let pids: Vec<i64> = runners.values().map(|&(_, pid)| pid).collect();
    let began = began(&pids);
    let codex: Vec<i64> = runners
        .values()
        .filter(|(c, _)| *c == "Codex")
        .map(|&(_, pid)| pid)
        .collect();
    let held_open = if codex.is_empty() {
        BTreeMap::new()
    } else {
        open(&codex)
    };
    let found: BTreeMap<&str, (&str, PathBuf)> = runners
        .iter()
        .filter_map(|(&id, &(runs, pid))| {
            let files = held_open.get(&pid).map_or(&[][..], Vec::as_slice);
            let start = began.get(&pid).copied();
            let t = transcripts::of(account.home, runs, pid, start, files, account.id);
            (!t.path.as_os_str().is_empty()).then_some((id, (runs, t.path)))
        })
        .collect();
    let held: BTreeMap<&str, Held> = found
        .iter()
        .map(|(&id, (runs, path))| {
            let held = Held {
                cli: runs,
                home: account.home,
                path,
            };
            (id, held)
        })
        .collect();
    let reserved: Vec<PathBuf> = settings.configured.values().cloned().collect();
    transcripts::unshared(&held, &reserved, account.id)
        .into_iter()
        .filter_map(|(id, file)| {
            let (file, _) = transcripts::open(&held[id], Some(file), account.id)?;
            let set = settings.windows.get(id).copied().unwrap_or(0);
            let mut window = set;
            let (usage, read) = tail::tail_of(file, held[id].cli, Usage::default(), &mut window);
            read.ok()?;
            if set > 0 && held[id].cli == "Claude Code" {
                window = set;
            } else if usage.tokens > window {
                // More than the window holds: the window is not this one.
                window = 0;
            }
            let figure = Figure {
                tokens: usage.tokens,
                window,
                path: held[id].path.to_path_buf(),
            };
            Some((id.to_owned(), figure))
        })
        .collect()
}
