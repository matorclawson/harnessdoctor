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

// ---------------------------------------------------------------------------
// Facts from files and listings, read only.

use crate::inventory::{parse_json, J};

fn field<'a>(j: &'a J, key: &str) -> Option<&'a J> {
    match j {
        J::Obj(o) => o.iter().rev().find(|(k, _)| k == key).map(|(_, v)| v),
        _ => None,
    }
}

fn str_of(j: Option<&J>) -> Option<String> {
    match j {
        Some(J::Str(s)) => Some(s.clone()),
        _ => None,
    }
}

fn int_of(j: Option<&J>) -> Option<i64> {
    match j {
        Some(J::Num(n)) => n.parse().ok(),
        _ => None,
    }
}

/// What a Hermes gateway says of itself in `{HERMES_HOME}/gateway.pid` and
/// `gateway_state.json`. The command line the pid file also holds is not read: it
/// can carry a token.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct HermesFacts {
    pub pid: Option<i64>,
    /// `starting`, `running`, `degraded`, `stopped`, `startup_failed` or what
    /// the gateway wrote.
    pub gateway_state: String,
    pub exit_reason: Option<String>,
    pub active_agents: i64,
    /// Each messaging platform and its state, by name.
    pub platforms: Vec<(String, String)>,
    pub home: Option<String>,
    /// Whole seconds since the gateway last stamped its state file.
    pub heartbeat_age_s: Option<i64>,
    /// No stamp, or one older than two minutes: the writer is dead or wedged.
    pub stale: bool,
}

/// The seconds after which a state file's stamp is suspect, as Hermes counts it.
pub const HERMES_STALE_S: i64 = 120;

/// Reads the two files, either of which may be missing; `None` where neither says
/// anything. `now` is Unix seconds.
pub fn hermes_facts(pid_file: &[u8], state_file: &[u8], now: i64) -> Option<HermesFacts> {
    let pid_json = parse_json(pid_file).ok();
    let state = parse_json(state_file).ok();
    // A legacy pid file is a bare integer.
    let mut pid = match &pid_json {
        Some(J::Num(n)) => n.parse().ok(),
        Some(j) => int_of(field(j, "pid")),
        None => None,
    };
    if pid_json
        .as_ref()
        .and_then(|j| str_of(field(j, "kind")))
        .is_some_and(|k| k != "hermes-gateway")
    {
        pid = None;
    }
    let s = state.as_ref();
    let gateway_state = s.and_then(|j| str_of(field(j, "gateway_state")));
    if pid.is_none() && gateway_state.is_none() {
        return None;
    }
    let mut platforms: Vec<(String, String)> = match s.and_then(|j| field(j, "platforms")) {
        Some(J::Obj(o)) => o
            .iter()
            .map(|(k, v)| (k.clone(), str_of(field(v, "state")).unwrap_or_default()))
            .collect(),
        _ => Vec::new(),
    };
    platforms.sort();
    let age = s
        .and_then(|j| str_of(field(j, "updated_at")))
        .and_then(|t| crate::parse::rfc3339(&t).map(|(s, _)| s))
        .map(|t| (now - t).max(0));
    Some(HermesFacts {
        pid: pid.or_else(|| s.and_then(|j| int_of(field(j, "pid")))),
        gateway_state: gateway_state.unwrap_or_default(),
        exit_reason: s.and_then(|j| str_of(field(j, "exit_reason"))),
        active_agents: s
            .and_then(|j| int_of(field(j, "active_agents")))
            .unwrap_or(0),
        platforms,
        home: pid_json
            .as_ref()
            .and_then(|j| str_of(field(j, "hermes_home")))
            .or_else(|| s.and_then(|j| str_of(field(j, "hermes_home")))),
        heartbeat_age_s: age,
        stale: age.is_none_or(|a| a > HERMES_STALE_S),
    })
}

/// A NanoClaw agent container, one per session.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct NanoContainer {
    /// The agent group's folder.
    pub folder: String,
    /// When it was started, in Unix milliseconds, from its name.
    pub started_ms: i64,
    pub up: bool,
}

/// `docker ps -a --format '{{.Names}}\t{{.Status}}'`: the lines that name a
/// NanoClaw container (`nanoclaw-v2-FOLDER-MILLISECONDS`), by start time.
pub fn nanoclaw_containers(listing: &str) -> Vec<NanoContainer> {
    let mut out: Vec<NanoContainer> = listing
        .lines()
        .filter_map(|l| {
            let (name, status) = l.split_once('\t').unwrap_or((l, ""));
            let rest = name.trim().strip_prefix("nanoclaw-v2-")?;
            let (folder, ms) = rest.rsplit_once('-')?;
            let started_ms: i64 = ms.parse().ok()?;
            (!folder.is_empty() && ms.len() >= 10).then(|| NanoContainer {
                folder: folder.to_string(),
                started_ms,
                up: status.trim_start().starts_with("Up"),
            })
        })
        .collect();
    out.sort_by(|a, b| (a.started_ms, &a.folder).cmp(&(b.started_ms, &b.folder)));
    out
}

/// A gateway as one JSON object, schema `hd.fleet.gateway.v1`, for the monitor
/// that will read it. Hermes facts are added where there are some.
pub fn row_json(g: &Gateway, hermes: Option<&HermesFacts>, at: i64) -> Vec<u8> {
    crate::json::encode(&row_value(g, hermes, at))
}

/// The same row as a value, to be put in a list.
pub fn row_value<'a>(
    g: &'a Gateway,
    hermes: Option<&'a HermesFacts>,
    at: i64,
) -> crate::json::Value<'a> {
    use crate::json::Value;
    let mut o: Vec<(&'static str, Value)> = vec![
        ("schema", Value::Text(b"hd.fleet.gateway.v1")),
        ("kind", Value::Text(g.kind.as_bytes())),
        ("role", Value::Text(g.role.as_bytes())),
        ("pid", Value::Number(g.pid)),
        ("command", Value::Text(g.command.as_bytes())),
        ("at", Value::Number(at)),
    ];
    if let Some(h) = hermes {
        o.push((
            "state",
            Value::Text(if h.stale {
                b"stale"
            } else {
                h.gateway_state.as_bytes()
            }),
        ));
        o.push(("active_agents", Value::Number(h.active_agents)));
        o.push((
            "platforms",
            Value::List(
                h.platforms
                    .iter()
                    .map(|(n, s)| {
                        Value::Object(vec![
                            ("name", Value::Text(n.as_bytes())),
                            ("state", Value::Text(s.as_bytes())),
                        ])
                    })
                    .collect(),
            ),
        ));
        if let Some(a) = h.heartbeat_age_s {
            o.push(("heartbeat_age_s", Value::Number(a)));
        }
    }
    Value::Object(o)
}
