//! `contracts/v1/collector/compare-run.json`: the sweep of a comparison at a
//! fake tmux, with the shipped rules. The Go program runs the same file.

mod fake;
mod json;

use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::path::Path;
use std::time::{Duration, Instant};

use harnessdoctor_census::capture::Tmux;
use harnessdoctor_census::compare::{sweep, Looking};
use harnessdoctor_census::{fields, screen, Process, Report, Seat};
use json::Json;

fn text(object: &Json, key: &str) -> String {
    object.object().get(key).map_or("", Json::text).to_owned()
}

fn one_of(value: &str, among: &[&'static str]) -> &'static str {
    among
        .iter()
        .find(|v| **v == value)
        .unwrap_or_else(|| panic!("unknown: {value}"))
}

#[test]
fn compare_run() {
    let root = concat!(env!("CARGO_MANIFEST_DIR"), "/../../..");
    let rules = screen::load_file(Path::new(&format!("{root}/config/rules.json"))).unwrap();
    let source = fs::read_to_string(format!("{root}/contracts/v1/collector/compare-run.json"));
    let cases = json::parse(&source.unwrap());
    assert!(!cases.list().is_empty());
    for (number, case) in cases.list().iter().enumerate() {
        let name = case["name"].text();
        let dir = std::env::temp_dir().join(format!("hd-compare-{}-{number}", std::process::id()));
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
        let report = Report {
            seats: case["seats"]
                .list()
                .iter()
                .map(|s| Seat {
                    name: s["name"].bytes(),
                    kind: one_of(s["kind"].text(), &["seat", "job", "helper"]),
                    runner: one_of(
                        s["runner"].text(),
                        &["running", "stopped", "no-runner", "unclear", "none"],
                    ),
                    evidence: s["evidence"].list().iter().map(Json::bytes).collect(),
                })
                .collect(),
            ..Report::default()
        };
        let looking = Looking {
            tmux: Tmux {
                program: program.as_os_str(),
                socket: None,
            },
            rules: &rules.rules,
            host: "h",
            at: 1_800_000_000,
            until: Instant::now() + Duration::from_secs(30),
        };
        let got = sweep(
            case["inventory"].text().as_bytes(),
            &looking,
            || (!unreadable).then(|| table.clone()),
            &report,
        );
        assert_eq!(got.is_err(), case["failed"].flag(), "{name}: {got:?}");
        let got = got.unwrap_or_default();
        let want = case["want"].list();
        assert_eq!(got.len(), want.len(), "{name}: {got:?}");
        for (got, want) in got.iter().zip(want) {
            let evidence: Vec<Vec<u8>> = want["evidence"].list().iter().map(Json::bytes).collect();
            assert_eq!(
                (&got.name, &got.row, &got.board, &got.rule, got.census),
                (
                    &want["name"].bytes(),
                    &text(want, "row"),
                    &text(want, "board"),
                    &text(want, "rule"),
                    want["census"].text()
                ),
                "{name}"
            );
            assert_eq!(
                (&got.evidence, got.agrees),
                (&evidence, want["agrees"].flag()),
                "{name}"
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
