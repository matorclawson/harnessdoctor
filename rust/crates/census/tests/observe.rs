//! `contracts/v1/collector/observed.json`: one look of the collector at a fake
//! tmux. The Go program runs the same file.

mod fake;
mod json;

use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::time::{Duration, Instant};

use harnessdoctor_census::capture::Tmux;
use harnessdoctor_census::follow::Entry;
use harnessdoctor_census::observe::observe;
use harnessdoctor_census::places::Row;
use harnessdoctor_census::{fields, screen, Process};
use json::Json;

fn text(object: &Json, key: &str) -> String {
    object.object().get(key).map_or("", Json::text).to_owned()
}

#[test]
fn observed() {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../contracts/v1/collector/observed.json"
    );
    let source = fs::read_to_string(path).unwrap();
    let file = json::parse(&source);
    // The file's own rules, which the product's reader finds in its own text.
    let start = source.find("\"rules\": ").unwrap() + "\"rules\": ".len();
    let end = source.find("\"cases\":").unwrap();
    let rules = screen::load(source[start..end].trim().trim_end_matches(',').as_bytes()).unwrap();
    assert!(!file["cases"].list().is_empty());
    for (number, case) in file["cases"].list().iter().enumerate() {
        let name = case["name"].text();
        let dir = std::env::temp_dir().join(format!("hd-observe-{}-{number}", std::process::id()));
        fs::create_dir(&dir).unwrap();
        let write = |file: &str, content: &str| fs::write(dir.join(file), content).unwrap();
        write("listing", case["listing"].text());
        write("stderr", case["stderr"].text());
        write("log", "");
        for (id, screen) in case["screens"].object() {
            write(&format!("screen.{id}"), screen.text());
        }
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
        let got = observe(
            &rows,
            &tmux,
            &rules.rules,
            || (!unreadable).then_some(table),
            1_800_000_000,
            Instant::now() + Duration::from_secs(30),
        );
        assert_eq!(got.problem, case["problem"].text(), "{name}");
        assert_eq!(got.capture_detail, case["captureDetail"].text(), "{name}");
        let want = case["want"].object();
        assert!(got.rows.keys().eq(want.keys()), "{name}: {:?}", got.rows);
        for (id, row) in &got.rows {
            let want = &want[id];
            assert_eq!(
                (&row.state[..], &row.rule[..], &row.pane[..], &row.hash[..]),
                (
                    want["state"].text(),
                    want["rule"].text(),
                    want["pane"].text(),
                    want["hash"].text()
                ),
                "{name}: {id}"
            );
        }
        let log = fs::read_to_string(dir.join("log")).unwrap();
        let calls: Vec<&str> = case["calls"].list().iter().map(Json::text).collect();
        assert_eq!(
            log.trim_end_matches('\n'),
            calls.join("\n"),
            "{name}: what tmux was asked"
        );
        fs::remove_dir_all(&dir).unwrap();
    }
}
