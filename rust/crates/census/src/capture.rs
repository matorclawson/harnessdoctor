//! The collector's look at tmux: one listing of every pane, then the screens of
//! the panes that rows are in, read in command sequences. This is the port of
//! the tmux calls of `samplePanes` in `pane_batch.go`. A screen is not kept:
//! only what `screen` and `status` say of it.

use std::collections::{BTreeMap, BTreeSet};
use std::ffi::OsStr;
use std::fs::File;
use std::io::Read;
use std::process::Command;
use std::time::{Duration, Instant};

use crate::command::{output, Failure};
use crate::screen::{self, Rule};
use crate::status;
use crate::sweep::{self, Swept};

/// Keep the original 114-pane failure boundary independent of argv layout.
const BATCH: usize = 114;

pub struct Tmux<'a> {
    /// `tmux`, or a path to it.
    pub program: &'a OsStr,
    pub socket: Option<&'a OsStr>,
}

#[derive(Debug)]
pub struct Taken {
    pub server: String,
    pub panes: BTreeMap<String, Swept>,
    /// Why the first screen that could not be captured was not, for this
    /// machine's log only: it can name a socket path. Empty where all were.
    pub capture_detail: String,
}

/// Why tmux could not be listed.
#[derive(Debug)]
pub struct Refused {
    /// As a rule.
    pub problem: &'static str,
    /// As tmux said it, for this machine's log only.
    pub detail: String,
    /// There is no tmux to hold a session, so the processes alone still tell of
    /// seats that need no pane.
    pub no_server: bool,
}

impl Tmux<'_> {
    /// One command or sequence, within a second and by `until`.
    fn run(&self, args: &[&str], until: Instant) -> Result<Vec<u8>, Failure> {
        let mut tmux = Command::new(self.program);
        if let Some(socket) = self.socket {
            tmux.arg("-S").arg(socket);
        }
        // Without a UTF-8 locale tmux replaces the tabs and other characters.
        tmux.args(args).env("LC_ALL", "C.UTF-8");
        output(
            &mut tmux,
            until.min(Instant::now() + Duration::from_secs(1)),
        )
    }
}

fn detail(failure: &Failure) -> String {
    String::from_utf8_lossy(&failure.detail()).into_owned()
}

fn refused(failure: Failure, until: Instant) -> Refused {
    let detail = detail(&failure);
    let no_server = matches!(failure, Failure::Missing)
        || detail.starts_with("no server running")
        || detail.starts_with("error connecting to") && detail.contains("No such file");
    Refused {
        // A command cut off by the end of the whole sweep did not itself hang.
        problem: match failure {
            Failure::TimedOut if Instant::now() >= until => "tmux.failed",
            _ => failure.rule(),
        },
        detail,
        no_server,
    }
}

/// 16 random bytes in hex, so that no screen can be taken for a label.
fn marker() -> std::io::Result<String> {
    let mut bytes = [0u8; 16];
    File::open("/dev/urandom")?.read_exact(&mut bytes)?;
    Ok(bytes.iter().map(|b| format!("{b:02x}")).collect::<String>() + ":")
}

/// Takes from a captured screen what a row may need of it.
fn read(pane: &mut Swept, rules: &[Rule], screen: &[u8]) {
    let (state, rule) = screen::classify(rules, &String::from_utf8_lossy(screen));
    pane.pane.state = state.into();
    pane.pane.rule = rule.into();
    pane.pane.hash = screen::hash(screen);
    pane.agy = status::model("agy", screen).unwrap_or_default();
    pane.codex = status::model("Codex", screen).unwrap_or_default();
}

/// Reads the screens of one sequence, and each by itself where that failed: one
/// pane that has gone ends the whole sequence.
fn capture(
    pipe: &mut Pipe<'_>,
    tmux: &Tmux,
    rules: &[Rule],
    taken: &mut Taken,
    ids: &[String],
    marker: &str,
    refine: &dyn Fn(&mut Swept, &[u8]),
    until: Instant,
) {
    if let Some(screens) = pipe(ids, until).filter(|s| s.len() == ids.len()) {
        // Reuse only pure screen facts inside this batch. Process evidence is per pane.
        let mut facts = std::collections::HashMap::new();
        for (id, bytes) in ids.iter().zip(&screens) {
            if let Some(p) = taken.panes.get_mut(id) {
                let entry = facts.entry(bytes.as_slice()).or_insert_with(|| {
                    read(p, rules, bytes);
                    (
                        p.pane.state.clone(),
                        p.pane.rule.clone(),
                        p.pane.hash.clone(),
                        p.agy.clone(),
                        p.codex.clone(),
                    )
                });
                (p.pane.state, p.pane.rule, p.pane.hash, p.agy, p.codex) = entry.clone();
                refine(p, bytes);
            }
        }
        return;
    }
    let labels: Vec<String> = (0..ids.len()).map(|n| format!("{marker}{n}")).collect();
    let result = if ids.len() > 8 {
        // Only exact numeric pane IDs from sweep::parse, and random hex labels.
        // No inventory text, session names or terminal data enter the command stream.
        let mut script = String::new();
        for (label, id) in labels.iter().zip(ids) {
            if !id
                .strip_prefix('%')
                .is_some_and(|v| !v.is_empty() && v.bytes().all(|b| b.is_ascii_digit()))
            {
                taken.capture_detail = "tmux.invalid_id".into();
                return;
            }
            script.push_str(&format!(
                "display-message -t {id} -p '{label}'\ncapture-pane -p -t {id}\n"
            ));
        }
        let mut cmd = Command::new(tmux.program);
        if let Some(socket) = tmux.socket {
            cmd.arg("-S").arg(socket);
        }
        cmd.args(["source-file", "-"]).env("LC_ALL", "C.UTF-8");
        crate::command::exchange(
            &mut cmd,
            until.min(Instant::now() + Duration::from_secs(1)),
            Some(script.into_bytes()),
        )
    } else {
        let mut args = Vec::new();
        for (label, id) in labels.iter().zip(ids) {
            if !args.is_empty() {
                args.push(";");
            }
            args.extend([
                "display-message",
                "-p",
                label.as_str(),
                ";",
                "capture-pane",
                "-p",
                "-t",
                id.as_str(),
            ]);
        }
        tmux.run(&args, until)
    };
    let out = match result {
        // A small sequence that ran is read for what it holds: a pane it has no
        // screen for stays unread. Only a wide one is asked again in parts.
        Ok(out)
            if ids.len() <= 8
                || out
                    .windows(marker.len())
                    .filter(|w| *w == marker.as_bytes())
                    .count()
                    == ids.len() =>
        {
            out
        }
        failure => {
            let cause = match &failure {
                Err(e) => e.rule(),
                Ok(_) => "tmux.incomplete",
            };
            if taken.capture_detail.is_empty() && ids.len() > 8 {
                taken.capture_detail = format!("{cause} batch of {} panes", ids.len());
            }
            if ids.len() > 8 && cause == "tmux.timeout" {
                for id in ids {
                    if let Some(pane) = taken.panes.get_mut(id) {
                        pane.pane.rule = "tmux.timeout".into();
                    }
                }
                return;
            }
            if ids.len() > 8 {
                // A client without source-file stdin support can still use small
                // direct commands. Never retry a wide batch once per pane.
                for chunk in ids.chunks(8) {
                    if Instant::now() >= until {
                        break;
                    }
                    capture(pipe, tmux, rules, taken, chunk, marker, refine, until);
                }
                return;
            }
            for id in ids {
                if Instant::now() >= until {
                    return;
                }
                let result = tmux.run(&["capture-pane", "-p", "-t", id], until);
                let Some(pane) = taken.panes.get_mut(id) else {
                    continue;
                };
                match result {
                    Ok(screen) => {
                        read(pane, rules, &screen);
                        refine(pane, &screen)
                    }
                    Err(failure) => {
                        let in_time = Instant::now() < until;
                        if in_time && matches!(failure, Failure::TimedOut) {
                            pane.pane.rule = "tmux.timeout".into();
                        }
                        if in_time && taken.capture_detail.is_empty() {
                            taken.capture_detail = format!("pane {id}: {}", detail(&failure));
                        }
                    }
                }
            }
            return;
        }
    };
    let mut rest = &out[..];
    let mut segments = Vec::new();
    let mark = marker.as_bytes();
    while let Some(at) = rest.windows(mark.len()).position(|w| w == mark) {
        segments.push(&rest[..at]);
        rest = &rest[at + mark.len()..];
    }
    segments.push(rest);
    for segment in segments.into_iter().skip(1) {
        let Some(end) = segment.iter().position(|&b| b == b'\n') else {
            continue;
        };
        let pane = std::str::from_utf8(&segment[..end])
            .ok()
            .and_then(|label| label.parse::<usize>().ok())
            .and_then(|n| ids.get(n))
            .and_then(|id| taken.panes.get_mut(id));
        if let Some(pane) = pane {
            read(pane, rules, &segment[end + 1..]);
            refine(pane, &segment[end + 1..]);
        }
    }
}

/// Lists every pane, with the server they are on. The listing ends by `until`.
pub fn list(tmux: &Tmux, until: Instant) -> Result<(String, BTreeMap<String, Swept>), Refused> {
    let listing = tmux
        .run(&["list-panes", "-a", "-F", sweep::FORMAT], until)
        .map_err(|f| refused(f, until))?;
    Ok(sweep::parse(&listing))
}

/// Lists every pane and reads the screens of those `wanted` names, each once and
/// none that is dead. `wanted` is asked once the panes are known, so that rows
/// can first be placed. Everything ends by `until`.
pub fn take(
    tmux: &Tmux,
    rules: &[Rule],
    wanted: impl FnOnce(&str, &BTreeMap<String, Swept>) -> Vec<String>,
    until: Instant,
) -> Result<Taken, Refused> {
    take_with(tmux, rules, wanted, until, &|_, _| {})
}
pub fn take_with(
    tmux: &Tmux,
    rules: &[Rule],
    wanted: impl FnOnce(&str, &BTreeMap<String, Swept>) -> Vec<String>,
    until: Instant,
    refine: &dyn Fn(&mut Swept, &[u8]),
) -> Result<Taken, Refused> {
    take_via(tmux, rules, wanted, until, refine, &mut |_, _| None)
}
pub type Pipe<'a> = dyn FnMut(&[String], Instant) -> Option<Vec<Vec<u8>>> + 'a;
pub fn take_via(
    tmux: &Tmux,
    rules: &[Rule],
    wanted: impl FnOnce(&str, &BTreeMap<String, Swept>) -> Vec<String>,
    until: Instant,
    refine: &dyn Fn(&mut Swept, &[u8]),
    pipe: &mut Pipe<'_>,
) -> Result<Taken, Refused> {
    let (server, panes) =
        match pipe(&[], until).and_then(|data| data.first().map(|d| sweep::parse(d))) {
            Some(pair) if !pair.1.is_empty() => pair,
            _ => list(tmux, until)?,
        };
    let ids = wanted(&server, &panes);
    let mut taken = Taken {
        server,
        panes,
        capture_detail: String::new(),
    };
    let marker = marker().map_err(|e| Refused {
        problem: "tmux.failed",
        detail: e.to_string(),
        no_server: false,
    })?;
    let mut listed = BTreeSet::new();
    let mut sequence = Vec::new();
    for id in ids {
        if !taken.panes.get(&id).is_some_and(|p| !p.pane.dead) || !listed.insert(id.clone()) {
            continue;
        }
        sequence.push(id);
        if sequence.len() >= BATCH {
            capture(
                pipe, tmux, rules, &mut taken, &sequence, &marker, refine, until,
            );
            sequence.clear();
        }
    }
    if !sequence.is_empty() {
        capture(
            pipe, tmux, rules, &mut taken, &sequence, &marker, refine, until,
        );
    }
    Ok(taken)
}
