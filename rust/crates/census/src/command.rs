//! The census command: its arguments, reading tmux and the process table, and
//! its exit status. This is the port of `censusCommand` in `census.go`, without
//! what each session runs and without `--compare`.

use std::ffi::OsString;
use std::io::{Read, Write};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{FileTypeExt, MetadataExt};
use std::os::unix::process::ExitStatusExt;
use std::path::PathBuf;
use std::process::{Command, ExitStatus, Stdio};
use std::sync::mpsc;
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use crate::{census_panes, go, join_processes, ps_rows, take_census, Pane, Rows, Socket};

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
}

fn options(args: &[OsString]) -> Option<Options> {
    let mut o = Options::default();
    let mut rest = args;
    while let Some((first, after)) = rest.split_first() {
        match (first.as_bytes(), after.first()) {
            (b"--show-logs", _) => {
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
            (b"--expect", Some(v)) if v.as_bytes().contains(&b'=') => {}
            _ => return None,
        }
        rest = &after[1..];
    }
    Some(o)
}

pub(crate) enum Failure {
    Missing,
    TimedOut,
    Exited(ExitStatus, Vec<u8>),
    Other(String),
}

impl Failure {
    /// Why tmux could not be read.
    fn rule(&self) -> &'static str {
        match self {
            Failure::TimedOut => "tmux.timeout",
            Failure::Missing => "tmux.missing",
            _ => "tmux.failed",
        }
    }

    /// For this machine's log only: it can name a socket path.
    fn detail(&self) -> Vec<u8> {
        match self {
            Failure::Missing => b"tmux was not found".to_vec(),
            Failure::TimedOut => b"tmux did not answer in time".to_vec(),
            Failure::Other(e) => e.clone().into_bytes(),
            Failure::Exited(status, stderr) => {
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

/// Runs a program and returns what it printed, giving up at `until`. The time
/// allowed covers the whole of it: starting the program, its running, and the
/// reading of everything it printed, including what a child of its own still
/// holds open.
pub(crate) fn output(command: &mut Command, until: Instant) -> Result<Vec<u8>, Failure> {
    if Instant::now() >= until {
        return Err(Failure::TimedOut);
    }
    let mut child = command
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| match e.kind() {
            std::io::ErrorKind::NotFound => Failure::Missing,
            _ => Failure::Other(e.to_string()),
        })?;
    let out = child.stdout.take().map(collect);
    let err = child.stderr.take().map(collect);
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
        Ok(out)
    } else {
        Err(Failure::Exited(status, err))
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

pub(crate) fn process_rows(format: &str, until: Instant) -> Result<Rows, String> {
    let mut ps = Command::new("ps");
    ps.args(["-axww", "-o", &format!("pid=,ppid=,uid=,{format}=")]);
    output(&mut ps, until)
        .map(|out| ps_rows(&out))
        .map_err(|_| NO_PROCESSES.to_string())
}

fn census(args: &[OsString], out: &mut dyn Write, log: &mut dyn Write) -> Result<(), String> {
    let o = options(args).ok_or(USAGE)?;
    if !o.compare.is_empty() {
        return Err("census --compare is not ported to Rust yet".into());
    }
    if o.emails {
        return Err("census --emails is not ported to Rust yet".into());
    }
    let until = Instant::now() + Duration::from_secs(30);
    let own = own_account(until).ok_or("the account could not be read")?;
    let explicit = !o.sockets.is_empty();
    let sockets = if explicit {
        o.sockets
    } else {
        own_sockets(own)
    };
    let (panes, read, problem) = list_panes(&sockets, until, log);
    // Processes are read for one account: the owner of the collector's socket,
    // or of the single socket asked about, else the one running this program.
    let mut asked = o.collector_socket;
    if asked.is_empty() && explicit && sockets.len() == 1 {
        asked = sockets[0].clone();
    }
    let account = Some(asked)
        .filter(|p| !p.is_empty())
        .and_then(|p| std::fs::metadata(p).ok())
        .map_or(own, |m| m.uid());
    let names = process_rows("comm", until)?;
    let arguments = process_rows("args", until)?;
    let table = join_processes(&names, &arguments, account.to_string().as_bytes());
    let mut report = take_census(&table, &panes);
    report.at = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_or(0, |d| d.as_secs() as i64);
    report.sockets = read;
    report.tmux_problem = problem.into();
    out.write_all(&report.encode()).map_err(|e| e.to_string())?;
    if !problem.is_empty() || sockets.is_empty() {
        return Err(INCOMPLETE.into());
    }
    Ok(())
}

/// Runs the census command and returns its exit status.
pub fn run(args: &[OsString], out: &mut dyn Write, log: &mut dyn Write) -> u8 {
    if args.first().is_some_and(|a| a == "gateways") {
        return crate::fleet::run(&args[1..], out, log);
    }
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

    #[test]
    fn a_feature_that_is_not_ported_is_refused_not_ignored() {
        for (flag, value) in [("--emails", None), ("--compare", Some("inventory.json"))] {
            let mut args = vec![OsString::from(flag)];
            args.extend(value.map(OsString::from));
            let (mut out, mut log) = (Vec::new(), Vec::new());
            assert_eq!(run(&args, &mut out, &mut log), 1, "{flag}");
            assert!(out.is_empty(), "{flag} printed a census");
            let said = String::from_utf8(log).expect("text");
            assert!(said.contains("not ported to Rust yet"), "{flag}: {said}");
        }
    }
}
