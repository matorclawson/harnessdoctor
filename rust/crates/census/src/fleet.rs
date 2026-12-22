//! `harnessdoctor-census gateways [--hermes-home DIR]...`: the gateways of other
//! agent products on this machine as one JSON object, read only. It reads the
//! process table, the Hermes state files and the list of Docker containers, each
//! within a deadline, and runs nothing else.

use std::ffi::OsString;
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use crate::command::{output, process_rows};
use crate::gateways::{
    hermes_facts, nanoclaw_containers, recognise, row_value, Gateway, HermesFacts,
};
use crate::join_processes;
use crate::json::{encode, Value};

const USAGE: &str = "usage: harnessdoctor-census gateways [--hermes-home DIR]...";
/// The most that is read of a state file.
const MAX_FILE: u64 = 1 << 20;

fn read_small(path: &Path) -> Vec<u8> {
    use std::io::Read;
    let Ok(f) = std::fs::File::open(path) else {
        return Vec::new();
    };
    let mut b = Vec::new();
    let _ = f.take(MAX_FILE).read_to_end(&mut b);
    b
}

/// The homes to look in: those asked for, else `HERMES_HOME`, else `~/.hermes`.
fn homes(asked: Vec<PathBuf>) -> Vec<PathBuf> {
    if !asked.is_empty() {
        return asked;
    }
    if let Some(h) = std::env::var_os("HERMES_HOME").filter(|v| !v.is_empty()) {
        return vec![h.into()];
    }
    std::env::var_os("HOME")
        .map(|h| vec![PathBuf::from(h).join(".hermes")])
        .unwrap_or_default()
}

fn options(args: &[OsString]) -> Option<Vec<PathBuf>> {
    let mut homes = Vec::new();
    let mut it = args.iter();
    while let Some(a) = it.next() {
        if a == "--hermes-home" {
            homes.push(PathBuf::from(it.next()?));
        } else {
            return None;
        }
    }
    Some(homes)
}

pub fn run(args: &[OsString], out: &mut dyn Write, log: &mut dyn Write) -> u8 {
    let Some(asked) = options(args) else {
        let _ = writeln!(log, "{USAGE}");
        return 2;
    };
    let until = Instant::now() + Duration::from_secs(10);
    let at = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_or(0, |d| d.as_secs() as i64);
    let table = match (process_rows("comm", until), process_rows("args", until)) {
        (Ok(n), Ok(a)) => join_processes(&n, &a, b"").into_iter().collect::<Vec<_>>(),
        _ => {
            let _ = writeln!(log, "the process table could not be read");
            return 1;
        }
    };
    let mut gateways: Vec<(Gateway, Option<HermesFacts>)> =
        recognise(&table).into_iter().map(|g| (g, None)).collect();
    // Hermes state files: one set a home. A gateway whose process is in the table
    // takes its facts; a home whose pid file names no process in the table is a row
    // of its own, as a gateway that is not running.
    for home in homes(asked) {
        let Some(f) = hermes_facts(
            &read_small(&home.join("gateway.pid")),
            &read_small(&home.join("gateway_state.json")),
            at,
        ) else {
            continue;
        };
        match gateways
            .iter_mut()
            .find(|(g, h)| g.kind == "hermes" && h.is_none() && Some(g.pid) == f.pid)
        {
            Some(slot) => slot.1 = Some(f),
            None => gateways.push((
                Gateway {
                    pid: f.pid.unwrap_or(0),
                    kind: "hermes",
                    role: "gateway",
                    command: "hermes gateway".into(),
                },
                Some(f),
            )),
        }
    }
    // NanoClaw's agent containers, if Docker is there and answers in time.
    let mut docker = Command::new("docker");
    docker.args(["ps", "-a", "--format", "{{.Names}}\t{{.Status}}"]);
    let containers = output(
        &mut docker,
        until.min(Instant::now() + Duration::from_secs(3)),
    )
    .map(|b| nanoclaw_containers(&String::from_utf8_lossy(&b)))
    .unwrap_or_default();
    let session_rows: Vec<Gateway> = containers
        .iter()
        .filter(|c| c.up)
        .map(|c| Gateway {
            pid: 0,
            kind: "nanoclaw",
            role: "session",
            command: format!("nanoclaw session {}", c.folder),
        })
        .collect();
    let rows: Vec<Value> = gateways
        .iter()
        .map(|(g, h)| row_value(g, h.as_ref(), at))
        .chain(session_rows.iter().map(|g| row_value(g, None, at)))
        .collect();
    let doc = Value::Object(vec![
        ("schema", Value::Text(b"hd.fleet.v1")),
        ("at", Value::Number(at)),
        ("gateways", Value::List(rows)),
    ]);
    if out.write_all(&encode(&doc)).is_err() {
        return 1;
    }
    0
}
