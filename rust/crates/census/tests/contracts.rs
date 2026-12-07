//! The cases of `contracts/v1` that the census port answers for. The Go
//! program runs the same files.

mod json;

use std::collections::BTreeMap;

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
fn places() {
    use harnessdoctor_census::places::{locate, Row, SampledPane};
    for c in cases("places.json") {
        let rows: Vec<Row> = c["rows"]
            .list()
            .iter()
            .map(|r| Row {
                id: r["id"].text().to_string(),
                cli: r["cli"].text().to_string(),
                name: r["name"].text().to_string(),
                pane: r["pane"].text().to_string(),
                session: r["session"].text().to_string(),
                server: r["tmux"].text().to_string(),
                followed: r["followed"].flag(),
            })
            .collect();
        let panes: BTreeMap<String, SampledPane> = c["panes"]
            .list()
            .iter()
            .map(|p| {
                (
                    p["id"].text().to_string(),
                    SampledPane {
                        sessions: p["sessions"]
                            .list()
                            .iter()
                            .map(|s| s.text().to_string())
                            .collect(),
                        dead: p["dead"].flag(),
                        ..SampledPane::default()
                    },
                )
            })
            .collect();
        let got = locate(&rows, c["server"].text(), &panes);
        let name = c["name"].text();
        for (id, want) in c["expect"].object() {
            if want["absent"].flag() {
                assert!(!got.contains_key(id.as_str()), "{name}: {id} was placed");
                continue;
            }
            let g = got.get(id.as_str()).cloned().unwrap_or_default();
            assert_eq!(g.pane, want["pane"].text(), "{name}: {id} pane");
            assert_eq!(g.rule, want["rule"].text(), "{name}: {id} rule");
            let exact = want["exact"].flag();
            if exact || !want["session"].text().is_empty() {
                assert_eq!(g.session, want["session"].text(), "{name}: {id} session");
            }
            if exact || !want["server"].text().is_empty() {
                assert_eq!(g.server, want["server"].text(), "{name}: {id} server");
            }
        }
    }
}

fn row_of(r: &Json) -> harnessdoctor_census::places::Row {
    harnessdoctor_census::places::Row {
        id: r["id"].text().to_string(),
        cli: r["cli"].text().to_string(),
        name: r["name"].text().to_string(),
        pane: r["pane"].text().to_string(),
        session: r["session"].text().to_string(),
        server: r["tmux"].text().to_string(),
        followed: r["followed"].flag(),
    }
}

#[test]
fn liveness() {
    use harnessdoctor_census::places::{locate, SampledPane};
    use harnessdoctor_census::sample::Sample;
    for c in cases("liveness.json") {
        let name = c["name"].text();
        let rows: Vec<_> = c["rows"].list().iter().map(row_of).collect();
        let table: Vec<Process> = c["processes"]
            .list()
            .iter()
            .map(|p| Process {
                pid: p["pid"].number(),
                parent: p["parent"].number(),
                name: p["name"].bytes(),
                args: fields(p["command"].text().as_bytes()),
                foreign: p["foreign"].flag(),
            })
            .collect();
        let mut sample = Sample {
            available: !c["noTmux"].flag(),
            problem: "tmux.failed".to_string(),
            server: "now".to_string(),
            ..Sample::default()
        };
        for p in c["panes"].list() {
            sample.panes.insert(
                p["id"].text().to_string(),
                SampledPane {
                    pid: p["pid"].number(),
                    dead: p["dead"].flag(),
                    state: "working".to_string(),
                    rule: "screen".to_string(),
                    sessions: vec![p["session"].text().to_string()],
                },
            );
        }
        if sample.available {
            sample.places = locate(&rows, "now", &sample.panes);
        }
        sample.judge(
            &rows,
            (!c["noProcesses"].flag()).then_some(table.as_slice()),
        );
        for t in &rows {
            let want = &c["want"][&t.id];
            let (state, rule) = sample.facts(t);
            let pane = sample.pane(t);
            assert_eq!(state, want["state"].text(), "{name}: {} state", t.id);
            assert_eq!(rule, want["rule"].text(), "{name}: {} rule", t.id);
            if !want["pane"].text().is_empty() {
                assert_eq!(pane, want["pane"].text(), "{name}: {} pane", t.id);
            }
        }
    }
}

#[test]
fn agreement() {
    use harnessdoctor_census::compare::{compare, Seen};
    use harnessdoctor_census::places::{locate, SampledPane};
    use harnessdoctor_census::sample::Sample;
    for c in cases("agreement.json") {
        let name = c["name"].text();
        let rows: Vec<_> = c["rows"].list().iter().map(row_of).collect();
        let table: Vec<Process> = c["processes"]
            .list()
            .iter()
            .map(|p| Process {
                pid: p["pid"].number(),
                parent: p["parent"].number(),
                name: p["name"].bytes(),
                args: fields(p["command"].text().as_bytes()),
                foreign: p["foreign"].flag(),
            })
            .collect();
        let mut sample = Sample {
            available: true,
            server: "now".to_string(),
            ..Sample::default()
        };
        let mut panes = Vec::new();
        for p in c["panes"].list() {
            panes.push(Pane {
                session: p["session"].bytes(),
                pane: p["pane"].bytes(),
                pid: p["pid"].number(),
                dead: p["dead"].flag(),
                socket: Vec::new(),
            });
            sample.panes.insert(
                p["pane"].text().to_string(),
                SampledPane {
                    pid: p["pid"].number(),
                    dead: p["dead"].flag(),
                    state: "working".to_string(),
                    rule: "screen".to_string(),
                    sessions: vec![p["session"].text().to_string()],
                },
            );
        }
        sample.places = locate(&rows, "now", &sample.panes);
        sample.judge(&rows, Some(table.as_slice()));
        let seen: BTreeMap<String, Seen> = rows
            .iter()
            .map(|t| {
                let (state, rule) = sample.facts(t);
                (t.id.clone(), Seen { state, rule })
            })
            .collect();
        let compared = compare(&rows, &seen, &take_census(&table, &panes));
        let want = c["want"].object();
        assert_eq!(compared.len(), want.len(), "{name}: seats compared");
        for r in &compared {
            let key = String::from_utf8(r.name.clone()).expect("a name");
            let w = &want[&key];
            assert_eq!(r.board, w["state"].text(), "{name}: {key} board");
            assert_eq!(r.census, w["census"].text(), "{name}: {key} census");
            let agreeing = !matches!(w["agrees"], Json::Bool(false));
            assert_eq!(r.agrees, agreeing, "{name}: {key} agrees");
        }
    }
}

#[test]
fn agrees_table() {
    for c in cases("agrees.json") {
        assert_eq!(
            harnessdoctor_census::compare::agrees(c["state"].text(), c["runner"].text()),
            c["agrees"].flag(),
            "{} with {}",
            c["state"].text(),
            c["runner"].text()
        );
    }
}
