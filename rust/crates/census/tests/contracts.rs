//! The cases of `contracts/v1` that the census port answers for. The Go
//! program runs the same files.

mod json;

use std::collections::BTreeMap;

use harnessdoctor_census::starts::parse_starts;
use harnessdoctor_census::usage::{parse_usage, Usage};
use harnessdoctor_census::{
    census_panes, fields, join_processes, listener_seat, ps_rows, take_census, Harness, Pane,
    Process, Socket,
};
use json::Json;

fn cases(name: &str) -> Vec<Json> {
    let path = format!(
        "{}/../../../contracts/v1/collector/{name}",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    match json::parse(&source) {
        Json::List(l) => {
            assert!(!l.is_empty(), "{name} holds no case");
            l
        }
        _ => panic!("{name} is not a list"),
    }
}

fn hex(s: &str) -> Vec<u8> {
    (0..s.len())
        .step_by(2)
        .map(|i| u8::from_str_radix(&s[i..i + 2], 16).expect("hex"))
        .collect()
}

fn process(p: &Json) -> Process {
    Process {
        pid: p["pid"].number(),
        parent: p["parent"].number(),
        name: p["name"].bytes(),
        args: p["args"].list().iter().map(Json::bytes).collect(),
        foreign: p["foreign"].flag(),
    }
}

fn pane(p: &Json) -> Pane {
    Pane {
        session: p["session"].bytes(),
        pane: p["pane"].bytes(),
        pid: p["pid"].number(),
        dead: p["dead"].flag(),
        socket: p["socket"].bytes(),
    }
}

#[test]
fn processes() {
    for c in cases("processes.json") {
        let got = join_processes(
            &ps_rows(c["names"].text().as_bytes()),
            &ps_rows(c["args"].text().as_bytes()),
            c["account"].text().as_bytes(),
        );
        let want: Vec<Process> = c["want"].list().iter().map(process).collect();
        assert_eq!(got, want, "{}", c["name"].text());
    }
}

#[test]
fn panes() {
    for c in cases("panes.json") {
        let got = census_panes(&c["socket"].bytes(), &c["listing"].bytes());
        let want: Vec<Pane> = c["want"].list().iter().map(pane).collect();
        assert_eq!(got, want, "{}", c["name"].text());
    }
}

#[test]
fn listeners() {
    for c in cases("listeners.json") {
        let p = Process {
            args: fields(c["command"].text().as_bytes()),
            foreign: c["foreign"].flag(),
            ..Process::default()
        };
        let got = listener_seat(&p).unwrap_or_default();
        assert_eq!(got, c["seat"].text().as_bytes(), "{}", c["name"].text());
    }
}

fn harnesses(found: &[Harness]) -> Vec<(String, i64, String)> {
    found
        .iter()
        .map(|h| {
            let seat = String::from_utf8_lossy(&h.seat).into_owned();
            (h.cli.to_string(), h.pid, seat)
        })
        .collect()
}

fn wanted(list: &Json) -> Vec<(String, i64, String)> {
    list.list()
        .iter()
        .map(|h| {
            let text = |k: &str| h[k].text().to_string();
            (text("cli"), h["pid"].number(), text("seat"))
        })
        .collect()
}

#[test]
fn census() {
    for c in cases("census.json") {
        let name = c["name"].text();
        let table: Vec<Process> = c["processes"]
            .list()
            .iter()
            .map(|p| Process {
                args: fields(p["command"].text().as_bytes()),
                ..process_without_args(p)
            })
            .collect();
        let panes: Vec<Pane> = c["panes"].list().iter().map(pane).collect();
        let got = take_census(&table, &panes);
        let want = &c["want"];
        let seats: BTreeMap<String, String> = got
            .seats
            .iter()
            .map(|s| {
                let seat = String::from_utf8_lossy(&s.name).into_owned();
                (seat, format!("{} {}", s.kind, s.runner))
            })
            .collect();
        let expected: BTreeMap<String, String> = want["seats"]
            .object()
            .iter()
            .map(|(k, v)| (k.clone(), v.text().to_string()))
            .collect();
        assert_eq!(seats, expected, "{name}: seats");
        assert_eq!(got.sessions.len(), want["sessions"].list().len(), "{name}");
        for (s, w) in got.sessions.iter().zip(want["sessions"].list()) {
            assert_eq!(s.name, w["name"].bytes(), "{name}");
            assert_eq!(s.socket, w["socket"].bytes(), "{name}");
            let listed: Vec<Vec<u8>> = w["panes"].list().iter().map(Json::bytes).collect();
            assert_eq!(s.panes, listed, "{name}");
            assert_eq!(harnesses(&s.harnesses), wanted(&w["harnesses"]), "{name}");
        }
        assert_eq!(
            harnesses(&got.headless),
            wanted(&want["headless"]),
            "{name}"
        );
        let listeners: Vec<Vec<u8>> = want["listeners"].list().iter().map(Json::bytes).collect();
        assert_eq!(got.listeners, listeners, "{name}: listeners");
    }
}

fn process_without_args(p: &Json) -> Process {
    Process {
        pid: p["pid"].number(),
        parent: p["parent"].number(),
        name: p["name"].bytes(),
        args: Vec::new(),
        foreign: p["foreign"].flag(),
    }
}

#[test]
fn census_report() {
    for c in cases("census-report.json") {
        let mut panes = Vec::new();
        for l in c["listings"].list() {
            let listing = match l["listingHex"].text() {
                "" => l["listing"].bytes(),
                h => hex(h),
            };
            panes.extend(census_panes(&l["socket"].bytes(), &listing));
        }
        let table = join_processes(
            &ps_rows(c["names"].text().as_bytes()),
            &ps_rows(c["args"].text().as_bytes()),
            c["account"].text().as_bytes(),
        );
        let mut got = take_census(&table, &panes);
        got.at = c["at"].number();
        got.tmux_problem = c["tmuxProblem"].bytes();
        got.sockets = c["sockets"]
            .list()
            .iter()
            .map(|s| Socket {
                name: s["name"].bytes(),
                problem: s["problem"].bytes(),
            })
            .collect();
        let got = String::from_utf8(got.encode()).expect("the census is UTF-8");
        assert_eq!(got, c["want"].text(), "{}", c["name"].text());
    }
}

#[test]
fn usage_records() {
    for case in cases("usage-record.json") {
        let name = case["name"].text();
        let (mut u, mut window) = (Usage::default(), 0);
        for line in case["lines"].list() {
            parse_usage(
                line.text().as_bytes(),
                case["cli"].text(),
                &mut u,
                &mut window,
            );
        }
        let want = &case["want"];
        let wanted = Usage {
            tokens: want["tokens"].number(),
            at: want["at"].number(),
            latency: want["latency"].number(),
            turn_start: want["turnStart"].number(),
            model: want["model"].text().to_string(),
            effort: want["effort"].text().to_string(),
            version: want["version"].text().to_string(),
            model_at: want["modelAt"].number(),
            model_since: want["modelSince"].number(),
            model_open: false,
        };
        assert_eq!(u, wanted, "{name}");
        assert_eq!(window, want["window"].number(), "{name}: window");
    }
}

#[test]
fn process_starts() {
    for case in cases("process-starts.json") {
        let name = case["name"].text();
        let got = parse_starts(case["listing"].text().as_bytes());
        let want: Vec<(i64, (i64, i64))> = case["want"]
            .object()
            .iter()
            .map(|(pid, w)| {
                (
                    pid.parse().expect("a process number"),
                    (w["at"].number(), w["nsec"].number()),
                )
            })
            .collect();
        let got: Vec<(i64, (i64, i64))> = got.into_iter().collect();
        let mut want = want;
        want.sort();
        assert_eq!(got, want, "{name}");
    }
}

#[test]
fn claude_session_match() {
    for c in cases("claude-session-match.json") {
        let matched = harnessdoctor_census::claude_session::matches(
            c["pid"].number(),
            c["recordedPid"].number(),
            c["session"].text(),
            c["startedMs"].number(),
            (c["at"].number(), c["nsec"].number()),
        );
        assert_eq!(matched, c["want"].flag(), "{}", c["name"].text());
    }
}
