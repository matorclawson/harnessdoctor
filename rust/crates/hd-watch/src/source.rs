//! What is read from the host: tmux panes and their screens, git, and the
//! vendor log directories. Everything here only reads.

use std::io::Read;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::mpsc;
use std::time::{Duration, Instant, SystemTime};

use crate::tier2::Truth;

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Pane {
    pub id: String,
    pub session: String,
    pub dead: bool,
    /// What runs in the pane in the foreground, as tmux names it.
    pub command: String,
    /// The process that tmux started in the pane.
    pub pid: i64,
    /// The pane's directory, as the bytes tmux gave: not always text.
    pub path: PathBuf,
}

impl Pane {
    /// Whether nothing but a shell is at the foreground.
    pub fn at_shell(&self) -> bool {
        matches!(
            self.command.trim_start_matches('-'),
            "sh" | "bash" | "zsh" | "fish" | "dash" | "ksh" | "tcsh" | "login"
        )
    }
}

impl Pane {
    /// Whether a coding-agent harness is at the foreground: its own screen
    /// shows when it is at work, so a quiet one is at its prompt.
    pub fn at_harness(&self) -> bool {
        let c = self.command.as_str();
        matches!(c, "claude" | "codex" | "agy" | "node")
            || c.split('.').count() == 3
                && c.split('.')
                    .all(|p| !p.is_empty() && p.bytes().all(|b| b.is_ascii_digit()))
    }
}

/// The longest any command run here may take. One that has not finished by then is
/// killed and reported as failed: a stuck `ps`, `lsof`, `tmux` or `git` must never hold
/// up the loop that looks at every seat.
pub const COMMAND_LIMIT: Duration = Duration::from_secs(10);

/// The most of a command's output that is read. A command that says more than this has
/// not given an answer that fits: that is an error, never a shortened answer.
const OUTPUT_CAP: u64 = 16 << 20;

/// What a bounded command wrote and how it ended.
pub struct Ran {
    pub status: std::process::ExitStatus,
    pub stdout: Vec<u8>,
    pub stderr: Vec<u8>,
}

/// Reads a pipe to its end: up to one byte more than the cap is kept, to tell a command
/// that said exactly the cap from one that said more, and the rest is read and thrown
/// away, so that the command is never held by a full pipe and can end. A read that
/// fails is an error; what had been read before it is dropped, not returned as if it
/// were the whole.
fn drain_all(mut p: impl Read) -> Result<Vec<u8>, String> {
    let mut buf = Vec::new();
    (&mut p)
        .take(OUTPUT_CAP + 1)
        .read_to_end(&mut buf)
        .map_err(|e| e.to_string())?;
    std::io::copy(&mut p, &mut std::io::sink()).map_err(|e| e.to_string())?;
    Ok(buf)
}

/// Ends a command and everything it started: each one runs as the leader of a process
/// group of its own, and the whole group is killed.
fn kill_group(pid: u32) {
    let _ = Command::new("/bin/sh")
        // No `--`: dash, the shell of Debian and Ubuntu, rejects it ("Illegal number"),
        // so the group would never be killed there.
        .args(["-c", &format!("kill -KILL -{pid} 2>/dev/null")])
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .status();
}

/// Runs a command with no input, and kills it, and whatever it started, if it has not
/// ended within `limit`. Output that is not complete when it ends, because something
/// it started still holds a pipe open, is an error, not an empty answer.
pub fn run_bounded(cmd: &mut Command, limit: Duration) -> Result<Ran, String> {
    let mut child = cmd
        .process_group(0)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| e.to_string())?;
    // Each pipe is drained on a thread of its own, so that a command with a lot to say
    // is not stopped by a full pipe while this one waits for it to end.
    let drain = |pipe: Option<Box<dyn Read + Send>>| {
        let (tx, rx) = mpsc::channel();
        std::thread::spawn(move || {
            let got = match pipe {
                Some(p) => drain_all(p),
                None => Ok(Vec::new()),
            };
            let _ = tx.send(got);
        });
        rx
    };
    let out = drain(
        child
            .stdout
            .take()
            .map(|p| Box::new(p) as Box<dyn Read + Send>),
    );
    let err = drain(
        child
            .stderr
            .take()
            .map(|p| Box::new(p) as Box<dyn Read + Send>),
    );
    let start = Instant::now();
    let status = loop {
        match child.try_wait().map_err(|e| e.to_string())? {
            Some(status) => break status,
            None if start.elapsed() >= limit => {
                kill_group(child.id());
                let _ = child.kill();
                let _ = child.wait();
                return Err(format!("timed out after {} s", limit.as_secs_f32()));
            }
            None => std::thread::sleep(Duration::from_millis(10)),
        }
    };
    // The command has ended; its output is already in the pipes, unless something it
    // started still holds them open. Then what came is not the whole of it, so there is
    // no answer, and what is left running is ended.
    let grace = Duration::from_millis(500);
    match (out.recv_timeout(grace), err.recv_timeout(grace)) {
        // A read that failed, part of the way through or at the start, is no answer: what
        // was read before it is not the whole of the output.
        (Ok(Err(e)), _) | (_, Ok(Err(e))) => {
            kill_group(child.id());
            Err(format!("its output could not be read to the end: {e}"))
        }
        (Ok(Ok(stdout)), Ok(Ok(stderr)))
            if stdout.len() as u64 > OUTPUT_CAP || stderr.len() as u64 > OUTPUT_CAP =>
        {
            kill_group(child.id());
            Err("its output is over the limit that is read".into())
        }
        (Ok(Ok(stdout)), Ok(Ok(stderr))) => Ok(Ran {
            status,
            stdout,
            stderr,
        }),
        _ => {
            kill_group(child.id());
            Err("its output was not complete: something it started still holds it open".into())
        }
    }
}

fn run_bytes(cmd: &mut Command) -> Result<Vec<u8>, String> {
    let out = run_bounded(cmd, COMMAND_LIMIT)?;
    if !out.status.success() {
        return Err(String::from_utf8_lossy(&out.stderr).trim().to_string());
    }
    Ok(out.stdout)
}

fn run(cmd: &mut Command) -> Result<String, String> {
    run_bytes(cmd).map(|b| String::from_utf8_lossy(&b).into_owned())
}

/// Reads a `list-panes` listing in the format asked for below, as bytes.
pub fn parse_panes(listing: &[u8]) -> Vec<Pane> {
    use std::os::unix::ffi::OsStrExt;
    let text = |b: &[u8]| String::from_utf8_lossy(b).into_owned();
    listing
        .split(|&b| b == b'\n')
        .filter_map(|l| {
            let f: Vec<&[u8]> = l.splitn(6, |&b| b == b'\t').collect();
            let numeric = f.first()?.strip_prefix(b"%")?;
            (f.len() == 6 && !numeric.is_empty() && numeric.iter().all(u8::is_ascii_digit)).then(
                || Pane {
                    id: text(f[0]),
                    dead: f[1] == b"1",
                    session: text(f[2]),
                    command: text(f[3]),
                    pid: text(f[4]).trim().parse().unwrap_or(0),
                    path: PathBuf::from(std::ffi::OsStr::from_bytes(f[5])),
                },
            )
        })
        .collect()
}

pub fn list_panes() -> Result<Vec<Pane>, String> {
    let fmt =
        "#{pane_id}\t#{pane_dead}\t#{session_name}\t#{pane_current_command}\t#{pane_pid}\t#{pane_current_path}";
    run_bytes(Command::new("tmux").args(["list-panes", "-a", "-F", fmt])).map(|t| parse_panes(&t))
}

/// `ps -axo pid=,ppid=` as pairs of a process and its parent.
pub fn parse_ps(text: &str) -> Vec<(i64, i64)> {
    text.lines()
        .filter_map(|l| {
            let mut f = l.split_whitespace();
            Some((f.next()?.parse().ok()?, f.next()?.parse().ok()?))
        })
        .collect()
}

/// `lsof -Fpf` over sockets that have reached CLOSE_WAIT: how many each process
/// holds. A `p` line names a process and each `f` line after it one socket.
pub fn parse_lsof(text: &str) -> std::collections::BTreeMap<i64, u32> {
    let mut out = std::collections::BTreeMap::new();
    let mut pid = None;
    for l in text.lines() {
        if let Some(n) = l.strip_prefix('p') {
            pid = n.trim().parse().ok();
        } else if l.starts_with('f') {
            if let Some(p) = pid {
                *out.entry(p).or_insert(0) += 1;
            }
        }
    }
    out
}

/// How many sockets the server has closed that a pane's processes still hold: those
/// of the pane's own process and every process below it.
pub fn dead_connections(
    pane_pid: i64,
    ps: &[(i64, i64)],
    held: &std::collections::BTreeMap<i64, u32>,
) -> u32 {
    if pane_pid <= 0 {
        return 0;
    }
    let mut tree = vec![pane_pid];
    let mut i = 0;
    while i < tree.len() && tree.len() < 4096 {
        let at = tree[i];
        let kids: Vec<i64> = ps
            .iter()
            .filter(|(p, parent)| *parent == at && !tree.contains(p))
            .map(|(p, _)| *p)
            .collect();
        tree.extend(kids);
        i += 1;
    }
    tree.iter().filter_map(|p| held.get(p)).sum()
}

/// The process table (process, parent) and how many sockets in CLOSE_WAIT each
/// process holds.
pub type Connections = (Vec<(i64, i64)>, std::collections::BTreeMap<i64, u32>);

/// The process table and the sockets in CLOSE_WAIT, or `None` where either could
/// not be read: nothing is then known, which is not the same as none.
pub fn read_connections() -> Option<Connections> {
    read_connections_with(
        Command::new("ps").args(["-axo", "pid=,ppid="]),
        Command::new("lsof").args(["-nP", "-iTCP", "-sTCP:CLOSE_WAIT", "-Fpf"]),
        COMMAND_LIMIT,
    )
}

/// `read_connections` with the two commands and the time they are given named, so
/// that a test can stall them. A command that does not end in time is killed and
/// nothing is known.
pub fn read_connections_with(
    ps: &mut Command,
    lsof: &mut Command,
    limit: Duration,
) -> Option<Connections> {
    let ps = run_bounded(ps, limit).ok()?;
    if !ps.status.success() {
        return None;
    }
    // lsof exits 1 when it finds nothing: that is an answer, if it is silent.
    let out = run_bounded(lsof, limit).ok()?;
    if !out.status.success() && !(out.stdout.is_empty() && out.stderr.is_empty()) {
        return None;
    }
    Some((
        parse_ps(&String::from_utf8_lossy(&ps.stdout)),
        parse_lsof(&String::from_utf8_lossy(&out.stdout)),
    ))
}

/// The last lines of a pane's screen, as text.
pub fn capture(pane: &str) -> Result<String, String> {
    run(Command::new("tmux").args(["capture-pane", "-p", "-t", pane, "-S", "-80"]))
}

/// What git says in a directory: the HEAD, the uncommitted change in short, and
/// the last commit's subject. Empty where it is no repository.
pub fn git_truth(dir: &Path) -> Truth {
    let git = |args: &[&str]| {
        run(Command::new("git").arg("-C").arg(dir).args(args))
            .map(|s| s.trim().to_string())
            .unwrap_or_default()
    };
    Truth {
        head: git(&["rev-parse", "HEAD"]),
        diff: git(&["diff", "--shortstat"]),
        subject: git(&["log", "-1", "--format=%s"]),
        oai_unread: None,
    }
}

/// Whether no vendor transcript under `home` has been written for `quiet`:
/// the Claude Code and Codex session logs are the host's own record of whether
/// a seat is doing anything. `None` where there is no such transcript to read.
pub fn logs_flat(home: &Path, quiet: Duration, now: SystemTime) -> Option<bool> {
    fn newest(dir: &Path, depth: u32, seen: &mut u32) -> Option<SystemTime> {
        let mut best: Option<SystemTime> = None;
        for e in std::fs::read_dir(dir).ok()?.flatten() {
            *seen += 1;
            if *seen > 5000 {
                break;
            }
            let Ok(m) = e.metadata() else { continue };
            let t = if m.is_dir() && depth > 0 {
                newest(&e.path(), depth - 1, seen)
            } else if e.path().extension().is_some_and(|x| x == "jsonl") {
                m.modified().ok()
            } else {
                None
            };
            best = best.max(t);
        }
        best
    }
    let mut seen = 0;
    let latest = [home.join(".claude/projects"), home.join(".codex/sessions")]
        .iter()
        .filter_map(|d| newest(d, 4, &mut seen))
        .max();
    latest.map(|t| now.duration_since(t).unwrap_or_default() >= quiet)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_stalled_command_is_killed_at_its_limit() {
        let start = Instant::now();
        let r = run_bounded(Command::new("sleep").arg("30"), Duration::from_millis(300));
        assert!(r.is_err_and(|e| e.contains("timed out")), "no timeout");
        assert!(
            start.elapsed() < Duration::from_secs(5),
            "{:?}",
            start.elapsed()
        );
    }

    #[test]
    fn output_held_open_by_a_descendant_is_an_error_and_the_descendant_is_ended() {
        let dir = std::env::temp_dir().join(format!("hd-watch-held-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let pidfile = dir.join("pid");
        // The parent exits at once, and the sleep it started keeps its output open.
        let script = format!("sleep 30 & echo $! > {}; echo hello", pidfile.display());
        let start = Instant::now();
        let r = run_bounded(
            Command::new("sh").args(["-c", &script]),
            Duration::from_secs(5),
        );
        assert!(
            r.as_ref().is_err_and(|e| e.contains("not complete")),
            "{:?}",
            r.map(|r| r.stdout)
        );
        assert!(
            start.elapsed() < Duration::from_secs(5),
            "{:?}",
            start.elapsed()
        );
        let pid: i32 = std::fs::read_to_string(&pidfile)
            .unwrap()
            .trim()
            .parse()
            .unwrap();
        // The group was killed: the descendant is gone (give the kernel a moment).
        let mut gone = false;
        for _ in 0..50 {
            let alive = Command::new("sh")
                .args(["-c", &format!("kill -0 {pid} 2>/dev/null")])
                .status()
                .unwrap()
                .success();
            if !alive {
                gone = true;
                break;
            }
            std::thread::sleep(Duration::from_millis(50));
        }
        assert!(gone, "the descendant {pid} is still running");
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn a_stalled_command_takes_its_descendants_with_it() {
        let dir = std::env::temp_dir().join(format!("hd-watch-stall-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let pidfile = dir.join("pid");
        let script = format!("sleep 30 & echo $! > {}; wait", pidfile.display());
        let r = run_bounded(
            Command::new("sh").args(["-c", &script]),
            Duration::from_millis(400),
        );
        assert!(r.is_err_and(|e| e.contains("timed out")));
        let pid: i32 = std::fs::read_to_string(&pidfile)
            .unwrap()
            .trim()
            .parse()
            .unwrap();
        let mut gone = false;
        for _ in 0..50 {
            let alive = Command::new("sh")
                .args(["-c", &format!("kill -0 {pid} 2>/dev/null")])
                .status()
                .unwrap()
                .success();
            if !alive {
                gone = true;
                break;
            }
            std::thread::sleep(Duration::from_millis(50));
        }
        assert!(gone, "the descendant {pid} is still running");
        let _ = std::fs::remove_dir_all(&dir);
    }

    /// A reader that returns some bytes, then fails.
    struct FailsAfter {
        data: &'static [u8],
        sent: bool,
        fail_at_start: bool,
    }

    impl Read for FailsAfter {
        fn read(&mut self, buf: &mut [u8]) -> std::io::Result<usize> {
            if !self.sent && !self.fail_at_start {
                self.sent = true;
                let n = self.data.len().min(buf.len());
                buf[..n].copy_from_slice(&self.data[..n]);
                return Ok(n);
            }
            Err(std::io::Error::other("the pipe broke"))
        }
    }

    #[test]
    fn a_pipe_that_fails_after_partial_data_is_an_error_not_a_short_answer() {
        let partial = FailsAfter {
            data: b"1 0\n2 1\n",
            sent: false,
            fail_at_start: false,
        };
        let e = drain_all(partial).unwrap_err();
        assert!(e.contains("pipe broke"), "{e}");
        let at_start = FailsAfter {
            data: b"",
            sent: false,
            fail_at_start: true,
        };
        assert!(drain_all(at_start).is_err());
        // A pipe that simply ends is the whole answer.
        assert_eq!(drain_all(&b"ok"[..]).unwrap(), b"ok");
    }

    #[test]
    fn output_over_the_cap_is_an_error_and_exactly_the_cap_is_not() {
        let over = run_bounded(
            Command::new("sh").args(["-c", "head -c 16777217 /dev/zero"]),
            Duration::from_secs(20),
        );
        assert!(
            over.as_ref().is_err_and(|e| e.contains("over the limit")),
            "{:?}",
            over.map(|r| r.stdout.len())
        );
        let exact = run_bounded(
            Command::new("sh").args(["-c", "head -c 16777216 /dev/zero"]),
            Duration::from_secs(20),
        )
        .unwrap();
        assert_eq!(exact.stdout.len(), 16 << 20);
    }

    #[test]
    fn a_command_with_a_lot_to_say_is_not_stopped_by_a_full_pipe() {
        // About 1 MiB: far more than a pipe holds before the reader takes it.
        let r = run_bounded(
            Command::new("sh").args(["-c", "head -c 1048576 /dev/zero | tr '\\0' x"]),
            Duration::from_secs(10),
        )
        .unwrap();
        assert!(r.status.success());
        assert_eq!(r.stdout.len(), 1 << 20);
    }

    #[test]
    fn a_stuck_socket_listing_leaves_the_sample_unknown_and_returns() {
        let start = Instant::now();
        let got = read_connections_with(
            Command::new("sh").args(["-c", "echo '1 0'"]),
            Command::new("sleep").arg("30"),
            Duration::from_millis(300),
        );
        assert!(got.is_none(), "a sample that never finished is not known");
        assert!(
            start.elapsed() < Duration::from_secs(5),
            "{:?}",
            start.elapsed()
        );
        // And a stuck process table does the same.
        let got = read_connections_with(
            Command::new("sleep").arg("30"),
            Command::new("sh").args(["-c", "true"]),
            Duration::from_millis(300),
        );
        assert!(got.is_none());
        // Both answering is a sample.
        let ok = read_connections_with(
            Command::new("sh").args(["-c", "echo '5 1'"]),
            Command::new("sh").args(["-c", "true"]),
            Duration::from_secs(5),
        );
        assert!(ok.is_some());
    }

    #[test]
    fn panes_are_read_from_a_listing() {
        let p = parse_panes(b"%1\t0\talpha\tzsh\t100\t/work/a\n%2\t1\tbeta\tclaude\t200\t/w\tb\njunk\n%x\t0\tc\tzsh\t1\t/\n%3\t0\tshort\n");
        assert_eq!(p.len(), 2);
        assert_eq!(
            (p[0].id.as_str(), p[0].session.as_str(), p[0].dead),
            ("%1", "alpha", false)
        );
        assert!(p[0].at_shell() && !p[1].at_shell() && p[1].at_harness() && !p[0].at_harness());
        assert!(p[1].dead);
        assert_eq!((p[0].pid, p[1].pid), (100, 200));
        assert_eq!(p[1].path, PathBuf::from("/w\tb"));
    }

    #[test]
    fn closed_sockets_are_counted_below_a_pane_process() {
        let ps = parse_ps(" 10 1\n 11 10\n 12 11\n 20 1\n 21 20\nbad\n");
        let held = parse_lsof("p12\nf5\nf6\np21\nf3\np99\nf1\n");
        assert_eq!(held[&12], 2);
        assert_eq!(dead_connections(10, &ps, &held), 2);
        assert_eq!(dead_connections(20, &ps, &held), 1);
        assert_eq!(dead_connections(11, &ps, &held), 2);
        assert_eq!(dead_connections(0, &ps, &held), 0);
        assert_eq!(dead_connections(77, &ps, &held), 0);
        // A loop in the table cannot hang it.
        assert_eq!(dead_connections(1, &[(1, 2), (2, 1)], &held), 0);
    }

    #[test]
    fn a_path_that_is_not_text_keeps_its_bytes() {
        use std::os::unix::ffi::OsStrExt;
        let p = parse_panes(b"%1\t0\ta\tzsh\t5\t/work/a\xffb\n");
        assert_eq!(p[0].path.as_os_str().as_bytes(), b"/work/a\xffb");
    }

    #[test]
    fn git_truth_of_something_that_is_no_repository_is_empty() {
        assert_eq!(
            git_truth(Path::new("/nonexistent-dir-for-hd-watch")),
            Truth::default()
        );
    }

    #[test]
    fn logs_with_no_vendor_directory_are_unknown_not_flat() {
        assert_eq!(
            logs_flat(
                Path::new("/nonexistent-dir-for-hd-watch"),
                Duration::from_secs(90),
                SystemTime::now()
            ),
            None
        );
    }

    #[test]
    fn a_log_written_just_now_is_not_flat() {
        let home = PathBuf::from(concat!(
            env!("CARGO_MANIFEST_DIR"),
            "/../../target/hd-watch-test-home"
        ));
        let _ = std::fs::remove_dir_all(&home);
        let dir = home.join(".claude/projects/-work");
        std::fs::create_dir_all(&dir).unwrap();
        std::fs::write(dir.join("s.jsonl"), "{}\n").unwrap();
        let now = SystemTime::now();
        assert_eq!(logs_flat(&home, Duration::from_secs(90), now), Some(false));
        assert_eq!(
            logs_flat(
                &home,
                Duration::from_secs(90),
                now + Duration::from_secs(600)
            ),
            Some(true)
        );
    }
}
