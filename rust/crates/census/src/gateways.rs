//! Gateways of other agent products, found read-only in the process table: the
//! OpenClaw and Hermes gateways, the NanoClaw host and the NemoClaw runtime. A
//! gateway has no tmux pane, so it is a row of its own kind, not a seat.
//!
//! What is kept of a command line is its words of choice (the executable and the
//! subcommands, as `openclaw gateway run`) and never a flag or its value: these
//! commands carry `--token`, `--password` and `--token-file`, and nothing here
//! may copy one. Rust only; the Go program does not know these products.

use crate::Process;

/// A gateway process that was recognised.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Gateway {
    pub pid: i64,
    /// `openclaw`, `hermes`, `nanoclaw` or `nemoclaw`.
    pub kind: &'static str,
    /// `gateway`, `host` or `runtime`.
    pub role: &'static str,
    /// The words of the command that name it, with no flag and no value.
    pub command: String,
}

fn text(b: &[u8]) -> String {
    String::from_utf8_lossy(b).into_owned()
}

fn base(w: &str) -> &str {
    w.rsplit('/').next().unwrap_or(w)
}

/// Flags whose value is the next word, so that the value is not taken for a
/// subcommand: `openclaw --profile dev gateway run`.
const VALUE_FLAGS: [&str; 6] = [
    "--profile",
    "--config",
    "--state-dir",
    "--log-level",
    "--container",
    "-c",
];

/// The subcommand words after position `at`: no flag, no flag value.
fn positionals(words: &[String], at: usize) -> Vec<&str> {
    let mut out = Vec::new();
    let mut i = at + 1;
    while i < words.len() && out.len() < 3 {
        let w = words[i].as_str();
        if w.starts_with('-') {
            if VALUE_FLAGS.contains(&w) {
                i += 1;
            }
        } else {
            out.push(w);
        }
        i += 1;
    }
    out
}

/// `tool gateway [run|start]`, and no other subcommand of the gateway: `status`,
/// `stop` and `install` are the tool asking about a gateway, not one.
fn runs_gateway(pos: &[&str]) -> bool {
    pos.first() == Some(&"gateway") && matches!(pos.get(1), None | Some(&"run") | Some(&"start"))
}

fn classify(p: &Process) -> Option<Gateway> {
    let mut words: Vec<String> = vec![text(&p.name)];
    words.extend(p.args.iter().map(|a| text(a)));
    let found = |kind: &'static str, role: &'static str, command: String| Gateway {
        pid: p.pid,
        kind,
        role,
        command,
    };
    for (i, w) in words.iter().enumerate() {
        let b = base(w);
        match b {
            "openclaw" | "openclaw.mjs" => {
                let pos = positionals(&words, i);
                if runs_gateway(&pos) {
                    let tail = pos.get(1).map_or(String::new(), |s| format!(" {s}"));
                    return Some(found(
                        "openclaw",
                        "gateway",
                        format!("openclaw gateway{tail}"),
                    ));
                }
            }
            "hermes" | "hermes-agent" | "hermes_cli.main" => {
                let pos = positionals(&words, i);
                if runs_gateway(&pos) {
                    let tail = pos.get(1).map_or(String::new(), |s| format!(" {s}"));
                    return Some(found("hermes", "gateway", format!("hermes gateway{tail}")));
                }
            }
            "index.js" if w.contains("/nanoclaw") && w.contains("/dist/") => {
                return Some(found("nanoclaw", "host", "nanoclaw".into()));
            }
            "nemoclaw-runtime" => {
                return Some(found("nemoclaw", "runtime", "nemoclaw-runtime".into()));
            }
            _ => {}
        }
    }
    None
}

/// The gateways in a process table, by process ID. A launcher and the child it
/// started with the same command are one gateway: the launcher's.
pub fn recognise(table: &[Process]) -> Vec<Gateway> {
    let mut found: Vec<(i64, Gateway)> = table
        .iter()
        .filter(|p| !p.foreign)
        .filter_map(|p| classify(p).map(|g| (p.parent, g)))
        .collect();
    let ids: Vec<(i64, &'static str, &'static str)> =
        found.iter().map(|(_, g)| (g.pid, g.kind, g.role)).collect();
    found.retain(|(parent, g)| !ids.contains(&(*parent, g.kind, g.role)));
    let mut out: Vec<Gateway> = found.into_iter().map(|(_, g)| g).collect();
    out.sort_by_key(|g| g.pid);
    out
}
