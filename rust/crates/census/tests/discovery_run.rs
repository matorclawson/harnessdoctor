//! `contracts/v1/collector/discovery-run.json`: one look for unregistered
//! sessions at a fake tmux. The Go program runs the same file.

mod fake;
mod json;

use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::time::{Duration, Instant};

use harnessdoctor_census::capture::Tmux;
use harnessdoctor_census::discovery::look;
use harnessdoctor_census::follow::Entry;
use harnessdoctor_census::places::Row;
use harnessdoctor_census::{fields, Process};
use json::Json;

fn text(object: &Json, key: &str) -> String {
    object.object().get(key).map_or("", Json::text).to_owned()
}

fn texts(list: &Json) -> Vec<String> {
    list.list().iter().map(|t| t.text().to_owned()).collect()
}

#[test]
fn discovery_run() {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../contracts/v1/collector/discovery-run.json"
    );
    let cases = json::parse(&fs::read_to_string(path).unwrap());
    assert!(!cases.list().is_empty());
    for (number, case) in cases.list().iter().enumerate() {
        let name = case["name"].text();
        let dir = std::env::temp_dir().join(format!("hd-look-{}-{number}", std::process::id()));
        fs::create_dir(&dir).unwrap();
        let write = |file: &str, content: &str| fs::write(dir.join(file), content).unwrap();
        write("listing", case["listing"].text());
        write("stderr", case["stderr"].text());
        write("log", "");
        let program = dir.join("tmux");
        let script = fake::TMUX
            .replace("{dir}", dir.to_str().unwrap())
            .replace("{exit}", &case["exit"].number().to_string());
        write("tmux", &script);
        fs::set_permissions(&program, fs::Permissions::from_mode(0o700)).unwrap();

        let rows: Vec<Entry> = case["rows"]
            .list()
            .iter()
            .map(|r| Entry {
                row: Row {
                    id: text(r, "id"),
                    pane: text(r, "pane"),
                    session: text(r, "session"),
                    server: text(r, "tmux"),
                    ..Row::default()
                },
                cli: text(r, "cli"),
                host: text(r, "host"),
            })
            .collect();
        let table: Vec<Process> = case["processes"]
            .list()
            .iter()
            .map(|p| Process {
                pid: p["pid"].number(),
                parent: p["parent"].number(),
                name: text(p, "name").into_bytes(),
                args: fields(text(p, "command").as_bytes()),
                foreign: false,
            })
            .collect();
        let unreadable = case.object().get("noProcesses").is_some_and(Json::flag);
        let tmux = Tmux {
            program: program.as_os_str(),
            socket: None,
        };
        let got = look(
            &rows,
            &tmux,
            || (!unreadable).then_some(table),
            "h",
            Instant::now() + Duration::from_secs(30),
        );
        assert_eq!(got.is_err(), case["failed"].flag(), "{name}");
        let got = got.unwrap_or_default();
        let keep: Vec<String> = got
            .keep
            .iter()
            .map(|e| format!("{} {} {} {}", e.row.id, e.cli, e.row.pane, e.row.server))
            .collect();
        let passing: Vec<String> = got
            .passing
            .iter()
            .map(|e| format!("{} {}", e.row.id, e.cli))
            .collect();
        assert_eq!(keep, texts(&case["keep"]), "{name}");
        assert_eq!(passing, texts(&case["passing"]), "{name}");
        let log = fs::read_to_string(dir.join("log")).unwrap();
        assert_eq!(
            log.trim_end_matches('\n'),
            texts(&case["calls"]).join("\n"),
            "{name}: what tmux was asked"
        );
        fs::remove_dir_all(&dir).unwrap();
    }
}
