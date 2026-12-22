//! The census is what is running on a machine, read from tmux and the process
//! table alone. This is the port of `census.go`; `contracts/v1/collector` holds
//! the cases both must pass.

pub mod activity;
pub mod command;
pub mod facts;
pub mod find;
pub mod fleet;
pub mod gateways;
mod go;
pub mod inventory;
mod json;
pub mod logs;
mod parse;
pub mod places;
mod regex;
pub mod tail;
mod unicode;
pub mod usage;

use std::collections::{BTreeMap, BTreeSet};

use json::Value;

pub use go::fields;

/// Why the census counts no pending mail.
pub const MAIL: &str = "not counted: no source of other seats' counts is configured";

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Process {
    pub pid: i64,
    pub parent: i64,
    /// The executable's name.
    pub name: Vec<u8>,
    pub args: Vec<Vec<u8>>,
    /// Belongs to another account: it names no seat.
    pub foreign: bool,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Pane {
    pub session: Vec<u8>,
    pub pane: Vec<u8>,
    pub pid: i64,
    pub dead: bool,
    /// The tmux socket's file name.
    pub socket: Vec<u8>,
}

#[derive(Debug, PartialEq)]
pub struct Harness {
    pub cli: &'static str,
    pub pid: i64,
    /// Outside every pane: the seat whose mail listener started it.
    pub seat: Vec<u8>,
}

#[derive(Debug, PartialEq)]
pub struct Session {
    pub name: Vec<u8>,
    pub socket: Vec<u8>,
    pub panes: Vec<Vec<u8>>,
    pub harnesses: Vec<Harness>,
}

#[derive(Debug, PartialEq)]
pub struct Seat {
    pub name: Vec<u8>,
    /// "seat", "job" or "helper".
    pub kind: &'static str,
    /// "running", "stopped", "no-runner", "unclear" or "none".
    pub runner: &'static str,
    pub evidence: Vec<Vec<u8>>,
}

#[derive(Debug, Default, PartialEq)]
pub struct Socket {
    pub name: Vec<u8>,
    pub problem: Vec<u8>,
}

#[derive(Debug, Default, PartialEq)]
pub struct Report {
    pub at: i64,
    pub tmux_problem: Vec<u8>,
    pub sockets: Vec<Socket>,
    pub seats: Vec<Seat>,
    pub sessions: Vec<Session>,
    /// Harness processes outside every pane.
    pub headless: Vec<Harness>,
    /// Seats with a mail listener.
    pub listeners: Vec<Vec<u8>>,
}

/// One `ps` listing of "pid ppid uid text" lines, by process number: parent,
/// account and the rest of the line.
pub type Rows = BTreeMap<i64, [Vec<u8>; 3]>;

pub fn ps_rows(listing: &[u8]) -> Rows {
    let mut rows = Rows::new();
    for line in listing.split(|&b| b == b'\n') {
        let (pid, rest) = go::cut_space(go::trim_space(line));
        let (parent, rest) = go::cut_space(go::trim_space(rest));
        let (uid, rest) = go::cut_space(go::trim_space(rest));
        if let (n, true) = go::atoi(pid) {
            rows.insert(
                n,
                [parent.to_vec(), uid.to_vec(), go::trim_space(rest).to_vec()],
            );
        }
    }
    rows
}

/// Joins the listing of names and the listing of arguments, by process number.
/// A number whose parent or account differs between them may have been used
/// again, so its arguments are not read.
pub fn join_processes(names: &Rows, arguments: &Rows, account: &[u8]) -> Vec<Process> {
    names
        .iter()
        .map(|(&pid, [parent, uid, text])| Process {
            pid,
            parent: go::atoi(parent).0,
            name: go::base(text).to_vec(),
            args: match arguments.get(&pid) {
                Some([p, u, args]) if p == parent && u == uid => fields(args),
                _ => Vec::new(),
            },
            foreign: uid != account,
        })
        .collect()
}

/// The panes of one socket's listing: pane, dead, first process and session,
/// tab separated.
pub fn census_panes(socket: &[u8], listing: &[u8]) -> Vec<Pane> {
    let mut panes = Vec::new();
    for line in listing.split(|&b| b == b'\n') {
        let f: Vec<&[u8]> = line.splitn(4, |&b| b == b'\t').collect();
        let &[pane, dead, pid, session] = f.as_slice() else {
            continue;
        };
        let number = pane.strip_prefix(b"%").unwrap_or_default();
        if number.is_empty() || !number.iter().all(u8::is_ascii_digit) {
            continue;
        }
        panes.push(Pane {
            session: session.to_vec(),
            pane: pane.to_vec(),
            pid: go::atoi(pid).0,
            dead: dead == b"1",
            socket: socket.to_vec(),
        });
    }
    panes
}

fn is_version(name: &[u8]) -> bool {
    let parts: Vec<&[u8]> = name.split(|&b| b == b'.').collect();
    parts.len() == 3
        && parts
            .iter()
            .all(|p| !p.is_empty() && p.iter().all(u8::is_ascii_digit))
}

/// The harness a process is, if it is one.
pub(crate) fn cli(p: &Process) -> Option<&'static str> {
    match p.name.as_slice() {
        b"codex" => Some("Codex"),
        b"claude" => Some("Claude Code"),
        b"agy" => Some("agy"),
        name if is_version(name)
            && p.args
                .first()
                .is_some_and(|a| a.windows(6).any(|w| w == b"claude")) =>
        {
            Some("Claude Code")
        }
        _ => None,
    }
}

fn valid_id(s: &[u8]) -> bool {
    (1..=80).contains(&s.len())
        && s != b"."
        && s != b".."
        && s.iter()
            .all(|b| b.is_ascii_alphanumeric() || b"_.-".contains(b))
}

/// The seat a mail listener waits for: the `--seat` given to an OpenAgentInbox
/// client running "notify listen" or "listen". Words after "--" belong to the
/// program it wakes.
pub fn listener_seat(p: &Process) -> Option<&[u8]> {
    if p.foreign || go::base(p.args.first()?) != b"openagentinbox-client" {
        return None;
    }
    let (mut seat, mut words): (&[u8], Vec<&[u8]>) = (b"", Vec::new());
    let mut args = p.args[1..].iter().map(Vec::as_slice);
    while let Some(a) = args.next().filter(|&a| a != b"--") {
        if a == b"--seat" && args.len() > 0 {
            // The word after it, even "--".
            seat = args.next().unwrap_or_default();
        } else if let Some(v) = a.strip_prefix(b"--seat=") {
            seat = v;
        } else if !a.starts_with(b"-") {
            words.push(a);
        }
    }
    let listening = matches!(
        words.as_slice(),
        [b"listen", ..] | [b"notify", b"listen", ..]
    );
    (valid_id(seat) && listening).then_some(seat)
}

pub(crate) struct Tree<'a> {
    pub(crate) by_pid: BTreeMap<i64, &'a Process>,
    pub(crate) children: BTreeMap<i64, Vec<&'a Process>>,
}

impl<'a> Tree<'a> {
    pub(crate) fn of(processes: &'a [Process]) -> Self {
        let mut t = Tree {
            by_pid: BTreeMap::new(),
            children: BTreeMap::new(),
        };
        for p in processes {
            t.by_pid.insert(p.pid, p);
            t.children.entry(p.parent).or_default().push(p);
        }
        t
    }

    /// The harness processes from a pane's first process down, nearest first,
    /// for a pane known by the names in `own`. What runs below another seat's
    /// mail listener is that seat's run, not the pane's, unless it belongs to
    /// another account.
    pub(crate) fn harnesses(&self, pid: i64, own: &[&[u8]]) -> Vec<&'a Process> {
        let (mut found, mut seen) = (Vec::new(), BTreeSet::new());
        let mut queue = std::collections::VecDeque::from([(pid, false)]);
        while let Some((id, below)) = queue.pop_front() {
            let Some(&p) = self.by_pid.get(&id) else {
                continue;
            };
            if !seen.insert(id) {
                continue;
            }
            let taken = below || listener_seat(p).is_some_and(|seat| !own.contains(&seat));
            if cli(p).is_some() && (!taken || p.foreign) {
                found.push(p);
            }
            queue.extend(
                self.children
                    .get(&id)
                    .into_iter()
                    .flatten()
                    .map(|c| (c.pid, taken)),
            );
        }
        found
    }

    /// The harness that runs from a pane's first process down, if any.
    pub(crate) fn harness(&self, pid: i64, own: &[&[u8]]) -> Option<&'static str> {
        self.harnesses(pid, own).first().and_then(|p| cli(p))
    }

    /// Whether that kind of harness runs from a pane's first process down.
    pub(crate) fn runs(&self, pid: i64, kind: &str, own: &[&[u8]]) -> bool {
        self.harnesses(pid, own)
            .iter()
            .any(|p| cli(p) == Some(kind))
    }

    /// Whether there is nothing but shells from a process down. One that is not
    /// in the table is not.
    fn only_shells(&self, pid: i64) -> bool {
        const SHELLS: [&[u8]; 8] = [
            b"sh", b"bash", b"zsh", b"fish", b"dash", b"ksh", b"tcsh", b"login",
        ];
        let Some(&root) = self.by_pid.get(&pid) else {
            return false;
        };
        let (mut only, mut seen, mut stack) = (true, BTreeSet::new(), vec![root]);
        while let Some(p) = stack.pop() {
            if !seen.insert(p.pid) {
                continue;
            }
            let name = p.name.strip_prefix(b"-").unwrap_or(&p.name);
            only = only && SHELLS.contains(&name) && cli(p).is_none();
            stack.extend(self.children.get(&p.pid).into_iter().flatten());
        }
        only
    }
}

/// Socket and session name.
type Key<'a> = (&'a [u8], &'a [u8]);

/// What is met going up from a process to the pane that holds it.
struct Above<'a> {
    pane: Option<Key<'a>>,
    /// Another harness is on the way.
    nested: bool,
    /// The seat of the nearest mail listener on the way.
    starter: Option<&'a [u8]>,
}

fn above<'a>(tree: &Tree<'a>, pane_of: &BTreeMap<i64, Key<'a>>, from: &'a Process) -> Above<'a> {
    let mut found = Above {
        pane: None,
        nested: false,
        starter: None,
    };
    let (mut p, mut seen) = (from, BTreeSet::new());
    loop {
        if let Some(&k) = pane_of.get(&p.pid) {
            found.pane = Some(k);
            return found;
        }
        match tree.by_pid.get(&p.parent) {
            Some(&parent) if seen.insert(p.parent) => p = parent,
            _ => return found,
        }
        found.nested = found.nested || cli(p).is_some();
        if found.starter.is_none() {
            found.starter = listener_seat(p);
        }
    }
}

/// A session whose name contains "-gate-" is a temporary job, not a seat.
fn is_job(session: &[u8]) -> bool {
    session.windows(6).any(|w| w == b"-gate-")
}

#[derive(Default)]
struct Seats(BTreeMap<Vec<u8>, Seat>);

impl Seats {
    /// Records evidence for a name; the stronger answer wins.
    fn say(
        &mut self,
        name: &[u8],
        kind: &'static str,
        runner: &'static str,
        evidence: Vec<Vec<u8>>,
    ) {
        fn strength(runner: &str) -> u8 {
            match runner {
                "none" => 1,
                "no-runner" => 2,
                "stopped" => 3,
                "unclear" => 4,
                "running" => 5,
                _ => 0,
            }
        }
        let seat = self.0.entry(name.to_vec()).or_insert_with(|| Seat {
            name: name.to_vec(),
            kind: "",
            runner: "",
            evidence: Vec::new(),
        });
        seat.evidence.extend(evidence);
        let kind = if kind == "seat" && is_job(name) {
            "job"
        } else {
            kind
        };
        if strength(runner) > strength(seat.runner) {
            (seat.kind, seat.runner) = (kind, runner);
        }
    }
}

fn started(h: &Harness, how: &str) -> Vec<u8> {
    format!("{} process {} {how}", h.cli, h.pid).into_bytes()
}

/// Sorts one process table and one pane listing. The time, the sockets read and
/// any tmux problem are the caller's to fill in.
pub fn take_census(processes: &[Process], panes: &[Pane]) -> Report {
    let tree = Tree::of(processes);
    let mut pane_of: BTreeMap<i64, Key> = BTreeMap::new();
    // Keyed by name and then socket, which is the order they are printed in.
    let mut sessions: BTreeMap<Key, Session> = BTreeMap::new();
    let mut stopped: BTreeMap<Key, bool> = BTreeMap::new();
    let mut helper: BTreeMap<Key, &[u8]> = BTreeMap::new();
    for p in panes {
        let k: Key = (&p.socket, &p.session);
        let order: Key = (&p.session, &p.socket);
        sessions
            .entry(order)
            .or_insert_with(|| Session {
                name: p.session.clone(),
                socket: p.socket.clone(),
                panes: Vec::new(),
                harnesses: Vec::new(),
            })
            .panes
            .push(p.pane.clone());
        let all = stopped.entry(k).or_insert(true);
        if p.dead {
            continue;
        }
        pane_of.insert(p.pid, k);
        *all = *all && tree.only_shells(p.pid);
        let first = tree.by_pid.get(&p.pid).copied();
        if let Some(seat) = first.and_then(listener_seat) {
            if seat != p.session.as_slice() {
                helper.insert(k, seat);
            }
        }
    }
    let mut headless = Vec::new();
    let mut listeners: BTreeSet<&[u8]> = BTreeSet::new();
    for p in processes {
        listeners.extend(listener_seat(p));
        let Some(cli) = cli(p) else { continue };
        let found = above(&tree, &pane_of, p);
        // Only the topmost harness counts.
        if found.nested {
            continue;
        }
        let mut harness = Harness {
            cli,
            pid: p.pid,
            seat: Vec::new(),
        };
        // A run of this account that another seat's listener started, at or
        // below the first process of a pane, is that seat's.
        let taken = |name: &[u8]| !p.foreign && found.starter.is_some_and(|s| s != name);
        match found.pane {
            Some((socket, name)) if !taken(name) => {
                if let Some(s) = sessions.get_mut(&(name, socket)) {
                    s.harnesses.push(harness);
                }
            }
            // Another account's work is not reported.
            None if p.foreign => {}
            _ => {
                harness.seat = found.starter.unwrap_or_default().to_vec();
                headless.push(harness);
            }
        }
    }
    headless.sort_by_key(|h| h.pid);
    let sessions: Vec<Session> = sessions
        .into_values()
        .map(|mut s| {
            s.panes.sort();
            s.harnesses.sort_by_key(|h| h.pid);
            s
        })
        .collect();

    let mut seats = Seats::default();
    for s in &sessions {
        let k: Key = (&s.socket, &s.name);
        let mut line = b"tmux ".to_vec();
        line.extend_from_slice(&s.socket);
        line.push(b' ');
        line.extend(s.panes.join(&b' '));
        let mut evidence = vec![go::trim_space(&line).to_vec()];
        evidence.extend(s.harnesses.iter().map(|h| started(h, "in a pane")));
        if !s.harnesses.is_empty() {
            seats.say(&s.name, "seat", "running", evidence);
        } else if let Some(of) = helper.get(&k) {
            let mut why = b"its pane is the mail listener of ".to_vec();
            why.extend_from_slice(of);
            evidence.push(why);
            seats.say(&s.name, "helper", "none", evidence);
        } else if stopped.get(&k) == Some(&true) {
            evidence.push(b"no harness: panes are dead or hold only shells".to_vec());
            seats.say(&s.name, "seat", "stopped", evidence);
        } else {
            evidence.push(b"no harness, but something other than a shell runs".to_vec());
            seats.say(&s.name, "seat", "unclear", evidence);
        }
    }
    for h in headless.iter().filter(|h| !h.seat.is_empty()) {
        let evidence = vec![started(h, "started by its mail listener")];
        seats.say(&h.seat, "seat", "running", evidence);
    }
    for name in &listeners {
        seats.say(name, "seat", "no-runner", vec![b"mail listener".to_vec()]);
    }
    Report {
        seats: seats.0.into_values().collect(),
        sessions,
        headless,
        listeners: listeners.into_iter().map(<[u8]>::to_vec).collect(),
        ..Report::default()
    }
}

fn texts(items: &[Vec<u8>]) -> Value<'_> {
    Value::List(items.iter().map(|s| Value::Text(s)).collect())
}

fn harnesses(items: &[Harness]) -> Value<'_> {
    Value::List(
        items
            .iter()
            .map(|h| {
                let mut o = vec![
                    ("cli", Value::Text(h.cli.as_bytes())),
                    ("pid", Value::Number(h.pid)),
                ];
                if !h.seat.is_empty() {
                    o.push(("seat", Value::Text(&h.seat)));
                }
                Value::Object(o)
            })
            .collect(),
    )
}

impl Report {
    /// The census as printed.
    pub fn encode(&self) -> Vec<u8> {
        let mut o = vec![("schema", Value::Number(2)), ("at", Value::Number(self.at))];
        if !self.tmux_problem.is_empty() {
            o.push(("tmux_problem", Value::Text(&self.tmux_problem)));
        }
        if !self.sockets.is_empty() {
            let sockets = self.sockets.iter().map(|s| {
                let mut o = vec![("name", Value::Text(&s.name))];
                if !s.problem.is_empty() {
                    o.push(("problem", Value::Text(&s.problem)));
                }
                Value::Object(o)
            });
            o.push(("sockets", Value::List(sockets.collect())));
        }
        let seats = self.seats.iter().map(|s| {
            Value::Object(vec![
                ("name", Value::Text(&s.name)),
                ("kind", Value::Text(s.kind.as_bytes())),
                ("runner", Value::Text(s.runner.as_bytes())),
                ("evidence", texts(&s.evidence)),
            ])
        });
        o.push(("seats", Value::List(seats.collect())));
        let sessions = self.sessions.iter().map(|s| {
            let mut o = vec![("name", Value::Text(&s.name))];
            if !s.socket.is_empty() {
                o.push(("socket", Value::Text(&s.socket)));
            }
            o.push(("panes", texts(&s.panes)));
            o.push(("harnesses", harnesses(&s.harnesses)));
            Value::Object(o)
        });
        o.push(("sessions", Value::List(sessions.collect())));
        o.push(("headless", harnesses(&self.headless)));
        o.push(("listeners", texts(&self.listeners)));
        o.push(("mail", Value::Text(MAIL.as_bytes())));
        json::encode(&Value::Object(o))
    }
}
