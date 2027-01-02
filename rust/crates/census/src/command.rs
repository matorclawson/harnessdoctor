//! The census command: its arguments, reading tmux and the process table, and
//! its exit status. This is the port of `censusCommand` in `census.go`, with the
//! `--compare` of `compare.go`.
//!
//! Stricter than Go in two places: nothing is used from a `ps` or `lsof` that did
//! not answer in time, and with no `HOME` no record of a session is read.

use std::collections::BTreeMap;
use std::ffi::{OsStr, OsString};
use std::io::{Read, Write};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{FileTypeExt, MetadataExt};
use std::os::unix::process::ExitStatusExt;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitStatus, Stdio};
use std::sync::mpsc;
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use crate::capture::Tmux;
use crate::compare::{look, unexpected, Compared, Looking};
use crate::json::{self, Value};
use crate::logs::{figures, Account, Figure};
use crate::{
    census_panes, go, inventory, join_processes, processes, ps_rows, running, screen, take_census,
    Pane, Process, Report, Rows, Socket,
};

const RULES: &[u8] = include_bytes!("../../../../config/rules.json");
const DIFFERENT: &str = "the board and the census disagree, or one could not be read";

const USAGE: &str = "usage: harnessdoctor census [--emails] [--socket PATH]... [--compare INVENTORY [--tmux-socket PATH] [--expect NAME=RUNNER]... [--show-logs]]";
const FORMAT: &str = "#{pane_id}\t#{pane_dead}\t#{pane_pid}\t#{session_name}";
const INCOMPLETE: &str = "the census is incomplete";
const NO_PROCESSES: &str = "the process table could not be read";

#[derive(Default)]
struct Options {
    sockets: Vec<OsString>,
    compare: OsString,
    collector_socket: OsString,
    emails: bool,
    show_logs: bool,
    expected: BTreeMap<Vec<u8>, Vec<u8>>,
}

fn options(args: &[OsString]) -> Option<Options> {
    let mut o = Options::default();
    let mut rest = args;
    while let Some((first, after)) = rest.split_first() {
        match (first.as_bytes(), after.first()) {
            (b"--show-logs", _) => {
                o.show_logs = true;
                rest = after;
                continue;
            }
            (b"--emails", _) => {
                o.emails = true;
                rest = after;
                continue;
            }
            (b"--socket", Some(v)) => o.sockets.push(v.clone()),
            (b"--compare", Some(v)) if o.compare.is_empty() => o.compare = v.clone(),
            (b"--tmux-socket", Some(v)) => o.collector_socket = v.clone(),
            (b"--expect", Some(v)) => {
                let v = v.as_bytes();
                let at = v.iter().position(|&b| b == b'=')?;
                o.expected.insert(v[..at].to_vec(), v[at + 1..].to_vec());
            }
            _ => return None,
        }
        rest = &after[1..];
    }
    Some(o)
}

pub(crate) enum Failure {
    Missing,
    TimedOut,
    /// With what it said on standard error and what it printed.
    Exited(ExitStatus, Vec<u8>, Vec<u8>),
    Other(String),
}

impl Failure {
    /// Why tmux could not be read.
    pub(crate) fn rule(&self) -> &'static str {
        match self {
            Failure::TimedOut => "tmux.timeout",
            Failure::Missing => "tmux.missing",
            _ => "tmux.failed",
        }
    }

    /// For this machine's log only: it can name a socket path.
    pub(crate) fn detail(&self) -> Vec<u8> {
        match self {
            Failure::Missing => b"tmux was not found".to_vec(),
            Failure::TimedOut => b"tmux did not answer in time".to_vec(),
            Failure::Other(e) => e.clone().into_bytes(),
            Failure::Exited(status, stderr, _) => {
                let said = go::trim_space(stderr);
                let line = said.split(|&b| b == b'\n').next().unwrap_or_default();
                if !line.is_empty() {
                    return line.to_vec();
                }
                match (status.code(), status.signal()) {
                    (Some(code), _) => format!("exit status {code}").into_bytes(),
                    (None, signal) => format!("signal: {}", signal.unwrap_or(0)).into_bytes(),
                }
            }
        }
    }
}

/// Reads a pipe to its end on a thread of its own and sends what it read. The
/// thread outlives a caller that gave up: it ends when the pipe closes.
fn collect(mut from: impl Read + Send + 'static) -> mpsc::Receiver<Vec<u8>> {
    let (send, got) = mpsc::channel();
    thread::spawn(move || {
        let mut all = Vec::new();
        let _ = from.read_to_end(&mut all);
        let _ = send.send(all);
    });
    got
}

/// What is kept of each end of what a program says on standard error, as Go's
/// `Output` does.
const SAID: usize = 32 << 10;

/// [`collect`] for standard error, which a program can fill without end: all of
/// it is read, and its first and last [`SAID`] bytes are sent. What lay between
/// is marked by a line of its own, so that no word is made of the two.
fn collect_ends(mut from: impl Read + Send + 'static) -> mpsc::Receiver<Vec<u8>> {
    let (send, got) = mpsc::channel();
    thread::spawn(move || {
        let mut first = Vec::new();
        let _ = from.by_ref().take(SAID as u64).read_to_end(&mut first);
        let mut last = Vec::new();
        let mut left_out = false;
        let mut part = [0; 4096];
        loop {
            match from.read(&mut part) {
                Ok(0) => break,
                Ok(n) => last.extend_from_slice(&part[..n]),
                Err(e) if e.kind() == std::io::ErrorKind::Interrupted => continue,
                Err(_) => break,
            }
            if let Some(over) = last.len().checked_sub(SAID).filter(|&over| over > 0) {
                last.drain(..over);
                left_out = true;
            }
        }
        if left_out {
            first.extend_from_slice(b"\n...\n");
        }
        first.append(&mut last);
        let _ = send.send(first);
    });
    got
}

/// Runs a program and returns what it printed, giving up at `until`. The time
/// allowed covers the whole of it: starting the program, its running, and the
/// reading of everything it printed, including what a child of its own still
/// holds open.
pub(crate) fn output(command: &mut Command, until: Instant) -> Result<Vec<u8>, Failure> {
    exchange(command, until, None)
}

pub(crate) fn exchange(
    command: &mut Command,
    until: Instant,
    input: Option<Vec<u8>>,
) -> Result<Vec<u8>, Failure> {
    if Instant::now() >= until {
        return Err(Failure::TimedOut);
    }
    let mut child = command
        .stdin(if input.is_some() {
            Stdio::piped()
        } else {
            Stdio::null()
        })
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| match e.kind() {
            std::io::ErrorKind::NotFound => Failure::Missing,
            _ => Failure::Other(e.to_string()),
        })?;
    // Never block the deadline loop on a full stdin pipe.
    let written = input.map(|bytes| {
        let mut stdin = child.stdin.take().expect("piped input");
        let (tx, rx) = mpsc::channel();
        thread::spawn(move || {
            let _ = tx.send(stdin.write_all(&bytes));
        });
        rx
    });
    let out = child.stdout.take().map(collect);
    let err = child.stderr.take().map(collect_ends);
    let status = loop {
        match child.try_wait() {
            Ok(Some(status)) => break status,
            Ok(None) if Instant::now() < until => thread::sleep(Duration::from_millis(5)),
            Ok(None) => {
                let _ = child.kill();
                let _ = child.wait();
                return Err(Failure::TimedOut);
            }
            Err(e) => return Err(Failure::Other(e.to_string())),
        }
    };
    let take = |got: Option<mpsc::Receiver<Vec<u8>>>| match got {
        None => Ok(Vec::new()),
        Some(got) => got.recv_timeout(until.saturating_duration_since(Instant::now())),
    };
    let (Ok(out), Ok(err)) = (take(out), take(err)) else {
        return Err(Failure::TimedOut);
    };
    if status.success() {
        if let Some(rx) = written {
            rx.recv_timeout(until.saturating_duration_since(Instant::now()))
                .map_err(|_| Failure::TimedOut)?
                .map_err(|e| Failure::Other(e.to_string()))?;
        }
        Ok(out)
    } else {
        Err(Failure::Exited(status, err, out))
    }
}

/// The real account running this program, as Go's `os.Getuid` says. The standard
/// library does not say, and the crate allows no unsafe code, so the system's
/// `id` is asked for the real user id (`-r`), not the effective one.
fn own_account(until: Instant) -> Option<u32> {
    // By absolute path, so that nothing on the search path is run in its place.
    let out = ["/usr/bin/id", "/bin/id"]
        .iter()
        .find_map(|id| output(Command::new(id).arg("-ru"), until).ok())?;
    std::str::from_utf8(&out).ok()?.trim().parse().ok()
}

/// This account's tmux sockets, in name order.
fn own_sockets(account: u32) -> Vec<OsString> {
    let base = std::env::var_os("TMUX_TMPDIR")
        .filter(|v| !v.is_empty())
        .unwrap_or_else(|| "/tmp".into());
    let dir = PathBuf::from(base).join(format!("tmux-{account}"));
    let Ok(entries) = std::fs::read_dir(dir).and_then(Iterator::collect::<Result<Vec<_>, _>>)
    else {
        return Vec::new();
    };
    let mut paths: Vec<OsString> = entries
        .iter()
        .filter(|e| e.file_type().is_ok_and(|t| t.is_socket()))
        .map(|e| e.path().into_os_string())
        .collect();
    paths.sort_by(|a, b| a.as_bytes().cmp(b.as_bytes()));
    paths
}

/// Reads every socket. A socket left behind by a server that has gone is not a
/// failure to read.
fn list_panes(
    sockets: &[OsString],
    until: Instant,
    log: &mut dyn Write,
) -> (Vec<Pane>, Vec<Socket>, &'static str) {
    let (mut panes, mut read, mut problem) = (Vec::new(), Vec::new(), "");
    for path in sockets {
        let name = go::base(path.as_bytes()).to_vec();
        let mut tmux = Command::new("tmux");
        tmux.arg("-S")
            .arg(path)
            .args(["list-panes", "-a", "-F", FORMAT])
            // Without a UTF-8 locale tmux replaces the tabs in its listing.
            .env("LC_ALL", "C.UTF-8");
        let one = until.min(Instant::now() + Duration::from_secs(1));
        let socket_problem = match output(&mut tmux, one) {
            Ok(listing) => {
                panes.extend(census_panes(&name, &listing));
                ""
            }
            Err(f) if f.detail().starts_with(b"no server running") => "no server",
            Err(f) => {
                problem = f.rule();
                let line = [
                    b"tmux socket ".as_slice(),
                    &name,
                    b" could not be read: ",
                    &f.detail(),
                    b"\n",
                ]
                .concat();
                let _ = log.write_all(&line);
                problem
            }
        };
        read.push(Socket {
            name,
            problem: socket_problem.into(),
        });
    }
    (panes, read, problem)
}

fn process_rows(format: &str, until: Instant) -> Result<Rows, String> {
    let mut ps = Command::new("ps");
    ps.args(["-axww", "-o", &format!("pid=,ppid=,uid=,{format}=")]);
    output(&mut ps, until)
        .map(|out| ps_rows(&out))
        .map_err(|_| NO_PROCESSES.to_string())
}

/// What a command printed, even when it then failed: `ps` and `lsof` do when a
/// listed process has gone.
fn printed(result: Result<Vec<u8>, Failure>) -> Vec<u8> {
    match result {
        Ok(out) | Err(Failure::Exited(_, _, out)) => out,
        Err(_) => Vec::new(),
    }
}

/// When each process began.
fn process_starts(pids: &str, until: Instant) -> BTreeMap<i64, i64> {
    let mut ps = Command::new("ps");
    ps.args(["-o", "pid=,lstart=", "-p", pids])
        .env("LC_ALL", "C")
        .env("TZ", "UTC0");
    let until = until.min(Instant::now() + Duration::from_secs(2));
    processes::starts(&printed(output(&mut ps, until)))
}

/// The files each process holds open.
fn open_files(pids: &[i64], until: Instant) -> BTreeMap<i64, Vec<Vec<u8>>> {
    if cfg!(target_os = "linux") {
        return pids.iter().map(|&pid| (pid, descriptors(pid))).collect();
    }
    let list: Vec<String> = pids.iter().map(i64::to_string).collect();
    let until = until.min(Instant::now() + Duration::from_secs(5));
    let ask = |program: &str| {
        let mut lsof = Command::new(program);
        lsof.args(["-n", "-P", "-a", "-p", &list.join(","), "-Fpn"]);
        output(&mut lsof, until)
    };
    let listing = match ask("lsof") {
        // It is not on a service's usual PATH.
        Err(Failure::Missing) => ask("/usr/sbin/lsof"),
        found => found,
    };
    processes::open_files(&printed(listing))
}

/// What a process holds open, from `/proc`, in the order of the descriptor names.
fn descriptors(pid: i64) -> Vec<Vec<u8>> {
    let Ok(entries) = std::fs::read_dir(format!("/proc/{pid}/fd")) else {
        return Vec::new();
    };
    let mut names: Vec<PathBuf> = entries.filter_map(|e| Some(e.ok()?.path())).collect();
    names.sort();
    names
        .iter()
        .filter_map(|name| std::fs::read_link(name).ok())
        .map(|path| path.into_os_string().into_encoded_bytes())
        .collect()
}

/// Adds what each harness of the census is running.
fn add_facts(report: &mut Report, table: &[Process], emails: bool, account: u32, until: Instant) {
    let mut all: Vec<_> = report
        .sessions
        .iter_mut()
        .flat_map(|s| s.harnesses.iter_mut())
        .chain(report.headless.iter_mut())
        .collect();
    if all.is_empty() {
        return;
    }
    let pids: Vec<String> = all.iter().map(|h| h.pid.to_string()).collect();
    let began = process_starts(&pids.join(","), until);
    let home = std::env::var_os("HOME").filter(|v| !v.is_empty());
    // With no HOME no record is read, so what is held open is not asked for.
    let holding: Vec<i64> = all
        .iter()
        .filter(|h| home.is_some() && (h.cli == "Codex" || h.cli == "agy"))
        .map(|h| h.pid)
        .collect();
    let open = if holding.is_empty() {
        BTreeMap::new()
    } else {
        open_files(&holding, until)
    };
    let held: Vec<Vec<PathBuf>> = all
        .iter()
        .map(|h| {
            open.get(&h.pid)
                .into_iter()
                .flatten()
                .map(|p| PathBuf::from(OsStr::from_bytes(p)))
                .collect()
        })
        .collect();
    // Only an agy process is asked about by its arguments.
    let args: Vec<Vec<_>> = all
        .iter()
        .map(|h| {
            table
                .iter()
                .find(|p| h.cli == "agy" && p.pid == h.pid)
                .map(|p| p.args.iter().map(|a| String::from_utf8_lossy(a)).collect())
                .unwrap_or_default()
        })
        .collect();
    let args: Vec<Vec<&str>> = args
        .iter()
        .map(|a| a.iter().map(AsRef::as_ref).collect())
        .collect();
    let asked: Vec<running::Running> = all
        .iter()
        .zip(&args)
        .zip(&held)
        .map(|((h, args), open)| running::Running {
            cli: h.cli,
            pid: h.pid,
            args,
            began: began.get(&h.pid).copied(),
            open,
        })
        .collect();
    // With no HOME, a place where nothing can be.
    let home = home.as_deref().map_or(Path::new("/dev/null"), Path::new);
    let records = running::facts(home, &asked, emails, account);
    for (harness, record) in all.iter_mut().zip(records) {
        harness.facts = Some(record);
    }
}

fn census(args: &[OsString], out: &mut dyn Write, log: &mut dyn Write) -> Result<(), String> {
    let o = options(args).ok_or(USAGE)?;
    let until = Instant::now() + Duration::from_secs(30);
    let own = own_account(until).ok_or("the account could not be read")?;
    let explicit = !o.sockets.is_empty();
    let sockets = if explicit {
        o.sockets.clone()
    } else {
        own_sockets(own)
    };
    let (panes, read, problem) = list_panes(&sockets, until, log);
    // Processes are read for one account: the owner of the collector's socket,
    // or of the single socket asked about, else the one running this program.
    let mut asked = o.collector_socket.clone();
    if asked.is_empty() && explicit && sockets.len() == 1 {
        asked = sockets[0].clone();
    }
    let account = Some(asked)
        .filter(|p| !p.is_empty())
        .and_then(|p| std::fs::metadata(p).ok())
        .map_or(own, |m| m.uid());
    let read_table = || {
        let names = process_rows("comm", until)?;
        let arguments = process_rows("args", until)?;
        Ok::<_, String>(join_processes(
            &names,
            &arguments,
            account.to_string().as_bytes(),
        ))
    };
    let table = read_table()?;
    let mut report = take_census(&table, &panes);
    report.at = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_or(0, |d| d.as_secs() as i64);
    report.sockets = read;
    report.tmux_problem = problem.into();
    if !o.compare.is_empty() {
        // The sweep looks as the collector does: at the socket it was started
        // with, or for one socket asked about, at that one.
        let socket = Some(o.collector_socket.as_os_str())
            .filter(|s| !s.is_empty())
            .or_else(|| (explicit && sockets.len() == 1).then(|| sockets[0].as_os_str()));
        return comparison(&o, socket, || read_table().ok(), &report, own, out, until);
    }
    add_facts(&mut report, &table, o.emails, account, until);
    out.write_all(&report.encode()).map_err(|e| e.to_string())?;
    if !problem.is_empty() || sockets.is_empty() {
        return Err(INCOMPLETE.into());
    }
    Ok(())
}

/// Sweeps the inventory, prints how it stands against the census, and says by
/// its error whether the two agree.
fn comparison(
    o: &Options,
    socket: Option<&OsStr>,
    mut processes: impl FnMut() -> Option<Vec<Process>>,
    report: &Report,
    own: u32,
    out: &mut dyn Write,
    until: Instant,
) -> Result<(), String> {
    let source = std::fs::read(&o.compare).map_err(|_| "the inventory could not be read")?;
    let rules = screen::load(RULES)?;
    let looking = Looking {
        tmux: Tmux {
            program: OsStr::new("tmux"),
            socket,
        },
        rules: &rules.rules,
        // Only an inventory without a row takes it, and no report shows it.
        host: "",
        at: report.at,
        until,
    };
    let settings = inventory::logs(&source)?;
    let swept = look(&source, &looking, &mut processes, report)?;
    let rows = &swept.compared;
    let unmet = unexpected(&o.expected, rows);
    let home = std::env::var_os("HOME").filter(|v| !v.is_empty());
    // With no HOME, a place where nothing can be.
    let account = Account {
        home: home.as_deref().map_or(Path::new("/dev/null"), Path::new),
        id: own,
    };
    let figures = figures(
        &swept.rows,
        &swept.seen,
        &settings,
        &processes().unwrap_or_default(),
        &account,
        |pids| {
            let pids: Vec<String> = pids.iter().map(i64::to_string).collect();
            process_starts(&pids.join(","), until)
        },
        |pids| {
            open_files(pids, until)
                .into_iter()
                .map(|(pid, files)| {
                    let paths = files.iter().map(|f| PathBuf::from(OsStr::from_bytes(f)));
                    (pid, paths.collect())
                })
                .collect()
        },
    );
    out.write_all(&compared(report, rows, &figures, o.show_logs, &unmet))
        .map_err(|e| e.to_string())?;
    if rows.iter().any(|r| !r.agrees) || !unmet.is_empty() || !report.tmux_problem.is_empty() {
        return Err(DIFFERENT.into());
    }
    Ok(())
}

/// The report of a comparison, with its members in the order Go writes a map.
fn compared(
    report: &Report,
    rows: &[Compared],
    figures: &BTreeMap<String, Figure>,
    show_logs: bool,
    unmet: &[&[u8]],
) -> Vec<u8> {
    let different = rows.iter().filter(|r| !r.agrees).count();
    let listed = rows.iter().map(|r| {
        let mut o = vec![("name", Value::Text(&r.name))];
        if !r.row.is_empty() {
            o.push(("row", Value::Text(r.row.as_bytes())));
        }
        o.push(("board", Value::Text(r.board.as_bytes())));
        if !r.rule.is_empty() {
            o.push(("rule", Value::Text(r.rule.as_bytes())));
        }
        o.push(("census", Value::Text(r.census.as_bytes())));
        let evidence = r.evidence.iter().map(|e| Value::Text(e));
        o.push(("evidence", Value::List(evidence.collect())));
        o.push(("agrees", Value::Bool(r.agrees)));
        if let Some(f) = figures.get(&r.row) {
            if f.tokens != 0 {
                o.push(("tokens", Value::Number(f.tokens)));
            }
            if f.window != 0 {
                o.push(("window", Value::Number(f.window)));
            }
            o.push(("transcript", Value::Bool(true)));
            if show_logs {
                o.push(("log", Value::Text(f.path.as_os_str().as_bytes())));
            }
        }
        Value::Object(o)
    });
    let sockets = report.sockets.iter().map(|s| {
        let mut o = vec![("name", Value::Text(&s.name))];
        if !s.problem.is_empty() {
            o.push(("problem", Value::Text(&s.problem)));
        }
        Value::Object(o)
    });
    json::encode(&Value::Object(vec![
        ("at", Value::Number(report.at)),
        ("compared", Value::Number(rows.len() as i64)),
        ("disagree", Value::Number(different as i64)),
        ("rows", Value::List(listed.collect())),
        // Go writes no list at all as null.
        (
            "sockets",
            if report.sockets.is_empty() {
                Value::Null
            } else {
                Value::List(sockets.collect())
            },
        ),
        (
            "unmet",
            Value::List(unmet.iter().map(|n| Value::Text(n)).collect()),
        ),
    ]))
}

/// Runs the census command and returns its exit status.
pub fn run(args: &[OsString], out: &mut dyn Write, log: &mut dyn Write) -> u8 {
    match census(args, out, log) {
        Ok(()) => 0,
        Err(e) => {
            let _ = writeln!(log, "{e}");
            1
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn drain_output_before_child_starts_reading_large_input() {
        let mut shell = Command::new("sh");
        shell.args(["-c", "head -c 2097152 /dev/zero; cat"]);
        let until = Instant::now() + Duration::from_secs(10);
        let Ok(out) = exchange(&mut shell, until, Some(vec![42; 2 << 20])) else {
            panic!("full duplex exchange failed");
        };
        assert_eq!(out.len(), 4 << 20);
        assert!(out[..2 << 20].iter().all(|b| *b == 0));
        assert!(out[2 << 20..].iter().all(|b| *b == 42));
    }

    #[test]
    fn only_the_ends_of_a_long_standard_error_are_kept() {
        let mut shell = Command::new("sh");
        shell.args([
            "-c",
            "{ echo first; head -c 200000 /dev/zero; echo last; } >&2; exit 3",
        ]);
        let got = output(&mut shell, Instant::now() + Duration::from_secs(10));
        let Err(Failure::Exited(status, said, _)) = got else {
            panic!("it did not exit");
        };
        assert_eq!(status.code(), Some(3));
        assert!(said.starts_with(b"first\n"));
        assert!(said.ends_with(b"last\n"));
        assert_eq!(said.len(), 2 * SAID + b"\n...\n".len());
    }

    #[test]
    fn a_child_holding_the_pipe_open_is_given_up_on_at_the_deadline() {
        let began = Instant::now();
        let until = began + Duration::from_millis(300);
        let mut shell = Command::new("sh");
        shell.args(["-c", "sleep 5 & exit 0"]);
        let got = output(&mut shell, until);
        assert!(matches!(got, Err(Failure::TimedOut)));
        assert!(began.elapsed() < Duration::from_secs(3));
    }

    #[test]
    fn nothing_is_started_after_the_deadline() {
        let until = Instant::now();
        let got = output(&mut Command::new("/no/such/program"), until);
        assert!(matches!(got, Err(Failure::TimedOut)));
    }
}

/// Same process ownership and sampling as the comparison command.
pub fn table(until: Instant) -> Option<Vec<Process>> {
    let uid = own_account(until)?;
    Some(join_processes(
        &process_rows("comm", until).ok()?,
        &process_rows("args", until).ok()?,
        uid.to_string().as_bytes(),
    ))
}

pub fn bounded(command: &mut Command, until: Instant) -> Option<Vec<u8>> {
    output(command, until).ok()
}

pub fn transcripts_for(
    rows: &[crate::follow::Entry],
    seen: &crate::observe::Observed,
    settings: &crate::inventory::Logs,
    table: &[Process],
    until: Instant,
) -> BTreeMap<String, crate::logs::Figure> {
    let Some(own) = own_account(until) else {
        return BTreeMap::new();
    };
    let home = std::env::var_os("HOME").unwrap_or_else(|| "/dev/null".into());
    figures(
        rows,
        seen,
        settings,
        table,
        &Account {
            home: Path::new(&home),
            id: own,
        },
        |pids| {
            let pids: Vec<String> = pids.iter().map(i64::to_string).collect();
            process_starts(&pids.join(","), until)
        },
        |pids| {
            open_files(pids, until)
                .into_iter()
                .map(|(pid, files)| {
                    let paths = files.iter().map(|f| PathBuf::from(OsStr::from_bytes(f)));
                    (pid, paths.collect())
                })
                .collect()
        },
    )
}
