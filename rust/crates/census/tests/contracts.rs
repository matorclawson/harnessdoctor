//! The cases of `contracts/v1` that the census port answers for. The Go
//! program runs the same files.

mod json;

use std::collections::BTreeMap;
use std::path::PathBuf;

use harnessdoctor_census::find::{find_logs, Machine, Placement, Sample, SampledPane, Target};
use harnessdoctor_census::logs::{
    claude_log, only_rollout, open_own, open_transcript, FileId, Transcript,
};
use harnessdoctor_census::places::{locate, parse_sweep, plan_moves};
use harnessdoctor_census::usage::{parse_usage, Usage};
use harnessdoctor_census::{
    activity::{activity_line, entry_activity},
    census_panes,
    facts::session_facts,
    fields, join_processes, listener_seat, ps_rows, take_census, Harness, Pane, Process, Socket,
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

#[test]
fn facts() {
    for c in cases("facts.json") {
        let name = c["name"].text();
        let cli = c["cli"].text();
        let lines: Vec<Vec<u8>> = c["lines"].list().iter().map(|l| l.bytes()).collect();
        let refs: Vec<&[u8]> = lines.iter().map(Vec::as_slice).collect();
        let held = c["held"].bytes();
        let got = session_facts(cli, &refs, &held);
        assert_eq!(got.model, c["model"].text(), "{name}: model");
        assert_eq!(got.effort, c["effort"].text(), "{name}: effort");
        assert_eq!(got.version, c["version"].text(), "{name}: version");
        assert_eq!(got.at, c["at"].number(), "{name}: at");
        assert_eq!(got.since, c["since"].number(), "{name}: since");
        assert_eq!(got.open, c["open"].flag(), "{name}: open");
    }
}

fn activity_cases() -> Json {
    let path = format!(
        "{}/../../../contracts/v1/collector/activity.json",
        env!("CARGO_MANIFEST_DIR")
    );
    json::parse(&std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}")))
}

#[test]
fn activity_lines() {
    let all = activity_cases();
    assert!(!all["lines"].list().is_empty());
    for c in all["lines"].list() {
        let name = c["name"].text();
        let got = activity_line(c["text"].text());
        assert_eq!(got, c["line"].text(), "{name}");
        assert!(got.chars().count() <= 120, "{name}: not bounded");
        assert_eq!(
            activity_line(&got),
            got,
            "{name}: cleaning again changes it"
        );
    }
}

#[test]
fn activity_entries() {
    let all = activity_cases();
    assert!(!all["entries"].list().is_empty());
    for c in all["entries"].list() {
        let entry = match c["entry_hex"].text() {
            "" => c["entry"].bytes(),
            h => hex(h),
        };
        let got = entry_activity(&entry, c["harness"].text());
        assert_eq!(got, c["line"].text(), "{}", c["name"].text());
    }
}

#[test]
fn usage() {
    for c in cases("usage.json") {
        let name = c["name"].text();
        let (mut u, mut window) = (Usage::default(), 0);
        for l in c["lines"].list() {
            parse_usage(&l.bytes(), c["cli"].text(), &mut u, &mut window);
        }
        for l in c["hexlines"].list() {
            parse_usage(&hex(l.text()), c["cli"].text(), &mut u, &mut window);
        }
        if !matches!(c["model"], Json::Null) {
            assert_eq!(u.model, c["model"].text(), "{name}: model");
        }
        assert_eq!(u.tokens, c["tokens"].number(), "{name}: tokens");
        assert_eq!(window, c["window"].number(), "{name}: window");
    }
}

/// Makes the files of a case under a new home, and says which account owns it.
fn tree(files: &Json, home_dir: &str, n: &mut u32) -> (std::path::PathBuf, u32) {
    use std::os::unix::fs::MetadataExt;
    *n += 1;
    let home = std::path::PathBuf::from(env!("CARGO_TARGET_TMPDIR"))
        .join(format!("logs-{n}"))
        .join(home_dir);
    let _ = std::fs::remove_dir_all(
        home.ancestors()
            .nth(if home_dir.is_empty() { 0 } else { 1 })
            .unwrap(),
    );
    std::fs::create_dir_all(&home).unwrap();
    for f in files.list() {
        let p = home.join(f["path"].text());
        std::fs::create_dir_all(p.parent().unwrap()).unwrap();
        if f["link"].text().is_empty() {
            std::fs::write(&p, f["text"].text()).unwrap();
        } else {
            std::os::unix::fs::symlink(home.join(f["link"].text()), &p).unwrap();
        }
    }
    let uid = std::fs::metadata(&home).unwrap().uid();
    (home, uid)
}

fn relative(home: &std::path::Path, p: Option<&std::path::Path>) -> String {
    p.map_or(String::new(), |p| {
        p.strip_prefix(home).unwrap().to_string_lossy().into_owned()
    })
}

#[test]
fn logs() {
    let path = format!(
        "{}/../../../contracts/v1/collector/logs.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let all = json::parse(&std::fs::read_to_string(path).unwrap());
    let mut n = 0;
    for c in all["claude"].list() {
        let (home, uid) = tree(&c["files"], c["home"].text(), &mut n);
        let got = claude_log(&home, c["pid"].number(), c["began"].number(), uid);
        let (path, config) = got.as_ref().map_or((None, None), |(p, c)| {
            (Some(p.as_path()), Some(c.as_path()))
        });
        assert_eq!(
            relative(&home, path),
            c["path"].text(),
            "{}",
            c["name"].text()
        );
        assert_eq!(
            relative(&home, config),
            c["config"].text(),
            "{}: config",
            c["name"].text()
        );
    }
    for c in all["codex"].list() {
        let (home, _) = tree(&c["files"], c["home"].text(), &mut n);
        let open: Vec<_> = c["open"]
            .list()
            .iter()
            .map(|p| home.join(p.text()))
            .collect();
        let got = only_rollout(&home, &open);
        assert_eq!(
            relative(&home, got.as_deref()),
            c["path"].text(),
            "{}",
            c["name"].text()
        );
    }
    for c in all["open"].list() {
        let (home, uid) = tree(&c["files"], c["home"].text(), &mut n);
        let told = c["told"].text();
        let file = (!told.is_empty()).then(|| {
            use std::os::unix::fs::MetadataExt;
            let target = if told == "same" {
                c["file"].text()
            } else {
                told
            };
            let m = std::fs::metadata(home.join(target)).unwrap();
            FileId {
                device: m.dev(),
                inode: m.ino(),
            }
        });
        let t = Transcript {
            path: home.join(c["file"].text()),
            cli: c["cli"].text().to_string(),
            home: home.clone(),
            file,
            ..Transcript::default()
        };
        assert_eq!(
            open_transcript(&t, uid).is_some(),
            c["opened"].flag(),
            "{}",
            c["name"].text()
        );
    }
    assert!(!all["own"].list().is_empty());
    for c in all["own"].list() {
        let (home, uid) = tree(&c["files"], c["home"].text(), &mut n);
        if c["other_account"].flag() && uid == 0 {
            continue;
        }
        let path = home.join(c["path"].text()); // an absolute path stays as it is
        assert_eq!(
            open_own(&path, uid).is_some(),
            c["opened"].flag(),
            "{}",
            c["name"].text()
        );
    }
}

#[test]
fn find_logs_cases() {
    let all = cases("findlogs.json");
    let mut n = 1000;
    for c in &all {
        let name = c["name"].text();
        let (home, uid) = tree(&c["files"], c["home"].text(), &mut n);
        let seats: Vec<Target> = c["seats"]
            .list()
            .iter()
            .map(|s| Target {
                id: s["id"].text().into(),
                cli: s["cli"].text().into(),
                pane: s["pane"].text().into(),
                session: s["session"].text().into(),
                log: if s["log"].text().is_empty() {
                    PathBuf::new()
                } else {
                    home.join(s["log"].text())
                },
                ..Target::default()
            })
            .collect();
        let mut sample = Sample::default();
        for (id, p) in c["panes"].object() {
            sample.panes.insert(
                id.clone(),
                SampledPane {
                    pid: p["pid"].number(),
                    dead: p["dead"].flag(),
                    sessions: p["sessions"]
                        .list()
                        .iter()
                        .map(|s| s.text().into())
                        .collect(),
                    ..SampledPane::default()
                },
            );
        }
        for (id, p) in c["places"].object() {
            sample.places.insert(
                id.clone(),
                Placement {
                    pane: p["pane"].text().into(),
                    rule: p["rule"].text().into(),
                    ..Placement::default()
                },
            );
        }
        for (id, cli) in c["running"].object() {
            sample.running.insert(id.clone(), cli.text().into());
        }
        let table: Option<Vec<Process>> = match &c["processes"] {
            Json::Null => None,
            list => Some(
                list.list()
                    .iter()
                    .map(|p| Process {
                        pid: p["pid"].number(),
                        parent: p["parent"].number(),
                        name: p["name"].bytes(),
                        args: p["args"].list().iter().map(Json::bytes).collect(),
                        foreign: p["foreign"].flag(),
                    })
                    .collect(),
            ),
        };
        let starts = |pids: &[i64]| -> BTreeMap<i64, i64> {
            pids.iter()
                .filter(|p| !matches!(c["starts"][&p.to_string()], Json::Null))
                .map(|p| (*p, c["starts"][&p.to_string()].number()))
                .collect()
        };
        let open = |pids: &[i64]| -> BTreeMap<i64, Vec<PathBuf>> {
            pids.iter()
                .map(|p| {
                    let held = c["open"][&p.to_string()].list();
                    (*p, held.iter().map(|f| home.join(f.text())).collect())
                })
                .collect()
        };
        let machine = Machine {
            starts: &starts,
            open: &open,
            uid,
        };
        let got = find_logs(
            &home,
            !c["off"].flag(),
            &seats,
            &sample,
            table.as_deref(),
            &machine,
        );
        let want = c["want"].object();
        assert_eq!(
            got.keys().collect::<Vec<_>>(),
            want.keys().collect::<Vec<_>>(),
            "{name}: rows"
        );
        for (id, w) in want {
            let g = &got[id];
            let rel =
                |p: &std::path::Path| relative(&home, (!p.as_os_str().is_empty()).then_some(p));
            assert_eq!(rel(&g.path), w["path"].text(), "{name}, {id}: path");
            assert_eq!(g.cli, w["cli"].text(), "{name}, {id}: cli");
            assert_eq!(rel(&g.config), w["config"].text(), "{name}, {id}: config");
            assert_eq!(g.model, w["model"].text(), "{name}, {id}: model");
            assert_eq!(g.unknown, w["unknown"].flag(), "{name}, {id}: unknown");
            if !matches!(w["started"], Json::Null) {
                assert_eq!(g.started, w["started"].number(), "{name}, {id}: started");
            }
        }
    }
}

#[test]
fn places() {
    for c in cases("places.json") {
        let name = c["name"].text();
        let rows: Vec<Target> = c["rows"]
            .list()
            .iter()
            .map(|r| Target {
                id: r["id"].text().into(),
                pane: r["pane"].text().into(),
                session: r["session"].text().into(),
                name: r["name"].text().into(),
                server: r["tmux"].text().into(),
                followed: r["followed"].flag(),
                ..Target::default()
            })
            .collect();
        let panes: BTreeMap<String, SampledPane> = c["panes"]
            .list()
            .iter()
            .map(|p| {
                (
                    p["id"].text().into(),
                    SampledPane {
                        dead: p["dead"].flag(),
                        sessions: p["sessions"]
                            .list()
                            .iter()
                            .map(|s| s.text().into())
                            .collect(),
                        ..SampledPane::default()
                    },
                )
            })
            .collect();
        let got = locate(&rows, c["server"].text(), &panes);
        assert_eq!(
            got.keys().collect::<Vec<_>>(),
            c["expect"].object().keys().collect::<Vec<_>>(),
            "{name}: rows with a place"
        );
        for (id, want) in c["expect"].object() {
            let g = &got[id];
            assert_eq!(g.pane, want["pane"].text(), "{name}: {id} pane");
            assert_eq!(g.rule, want["rule"].text(), "{name}: {id} rule");
            assert_eq!(g.session, want["session"].text(), "{name}: {id} session");
            assert_eq!(g.server, want["server"].text(), "{name}: {id} server");
        }
    }
}

#[test]
fn judge() {
    for c in cases("judge.json") {
        let name = c["name"].text();
        let rows: Vec<Target> = c["rows"]
            .list()
            .iter()
            .map(|r| Target {
                id: r["id"].text().into(),
                cli: r["cli"].text().into(),
                pane: r["pane"].text().into(),
                session: r["session"].text().into(),
                name: r["name"].text().into(),
                followed: r["followed"].flag(),
                ..Target::default()
            })
            .collect();
        let mut sample = Sample {
            server: c["server"].text().into(),
            ..Sample::default()
        };
        for (id, p) in c["panes"].object() {
            sample.panes.insert(
                id.clone(),
                SampledPane {
                    pid: p["pid"].number(),
                    dead: p["dead"].flag(),
                    sessions: p["sessions"]
                        .list()
                        .iter()
                        .map(|s| s.text().into())
                        .collect(),
                    ..SampledPane::default()
                },
            );
        }
        for (id, p) in c["places"].object() {
            sample.places.insert(
                id.clone(),
                Placement {
                    pane: p["pane"].text().into(),
                    rule: p["rule"].text().into(),
                    session: p["session"].text().into(),
                    server: p["server"].text().into(),
                },
            );
        }
        let table: Option<Vec<Process>> = match &c["processes"] {
            Json::Null => None,
            list => Some(
                list.list()
                    .iter()
                    .map(|p| Process {
                        pid: p["pid"].number(),
                        parent: p["parent"].number(),
                        name: p["name"].bytes(),
                        args: p["args"].list().iter().map(Json::bytes).collect(),
                        foreign: p["foreign"].flag(),
                    })
                    .collect(),
            ),
        };
        sample.judge(&rows, table.as_deref());
        let want = &c["want"];
        let places: Vec<(&String, [&str; 4])> = sample
            .places
            .iter()
            .map(|(id, p)| (id, [&*p.pane, &*p.rule, &*p.session, &*p.server]))
            .collect();
        let wanted: Vec<(&String, [&str; 4])> = want["places"]
            .object()
            .iter()
            .map(|(id, p)| {
                (
                    id,
                    [
                        p["pane"].text(),
                        p["rule"].text(),
                        p["session"].text(),
                        p["server"].text(),
                    ],
                )
            })
            .collect();
        assert_eq!(places, wanted, "{name}: places");
        let running: Vec<(&String, &str)> = sample
            .running
            .iter()
            .map(|(k, v)| (k, v.as_str()))
            .collect();
        let wanted: Vec<(&String, &str)> = want["running"]
            .object()
            .iter()
            .map(|(k, v)| (k, v.text()))
            .collect();
        assert_eq!(running, wanted, "{name}: running");
        let set = |s: &std::collections::BTreeSet<String>| s.iter().cloned().collect::<Vec<_>>();
        let list = |k: &str| {
            want[k]
                .list()
                .iter()
                .map(|v| v.text().to_string())
                .collect::<Vec<_>>()
        };
        assert_eq!(set(&sample.exited), list("exited"), "{name}: exited");
        assert_eq!(set(&sample.headless), list("headless"), "{name}: headless");
        assert_eq!(
            set(&sample.listening),
            list("listening"),
            "{name}: listening"
        );
        assert_eq!(sample.blind, want["blind"].flag(), "{name}: blind");
    }
}

fn sweep_target(r: &Json) -> Target {
    Target {
        id: r["ID"].text().into(),
        cli: r["CLI"].text().into(),
        pane: r["Pane"].text().into(),
        session: r["Session"].text().into(),
        name: r["Name"].text().into(),
        server: r["Tmux"].text().into(),
        followed: r["Followed"].flag(),
        ..Target::default()
    }
}

fn sweep_panes(panes: &Json) -> BTreeMap<String, SampledPane> {
    panes
        .object()
        .iter()
        .map(|(id, p)| {
            (
                id.clone(),
                SampledPane {
                    pid: p["PID"].number(),
                    dead: p["Dead"].flag(),
                    sessions: p["Sessions"]
                        .list()
                        .iter()
                        .map(|s| s.text().into())
                        .collect(),
                    path: match p["path_hex"].text() {
                        "" => p["Path"].bytes(),
                        h => hex(h),
                    },
                    activity: p["Activity"].number(),
                },
            )
        })
        .collect()
}

#[test]
fn sweep() {
    let path = format!(
        "{}/../../../contracts/v1/collector/sweep.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let all = json::parse(&std::fs::read_to_string(path).unwrap());
    for c in all["parse"].list() {
        let name = c["name"].text();
        let listing = match c["listing_hex"].text() {
            "" => c["listing"].bytes(),
            h => hex(h),
        };
        let (server, panes) = parse_sweep(&listing);
        assert_eq!(server, c["server"].text(), "{name}: server");
        let want = sweep_panes(&c["panes"]);
        let got: Vec<_> = panes
            .iter()
            .map(|(i, p)| (i, p.pid, p.dead, &p.sessions, &p.path, p.activity))
            .collect();
        let wanted: Vec<_> = want
            .iter()
            .map(|(i, p)| (i, p.pid, p.dead, &p.sessions, &p.path, p.activity))
            .collect();
        assert_eq!(got, wanted, "{name}: panes");
    }
    for c in all["closed"].list() {
        let sample = Sample {
            available: c["available"].flag(),
            blind: c["blind"].flag(),
            server: c["server"].text().into(),
            panes: sweep_panes(&c["panes"]),
            places: [(
                c["row"]["ID"].text().to_string(),
                Placement {
                    rule: c["rule"].text().into(),
                    ..Placement::default()
                },
            )]
            .into(),
            listening: c["listening"]
                .list()
                .iter()
                .map(|s| s.text().to_string())
                .collect(),
            headless: c["headless"]
                .list()
                .iter()
                .map(|s| s.text().to_string())
                .collect(),
            ..Sample::default()
        };
        assert_eq!(
            sample.closed(&sweep_target(&c["row"])),
            c["want"].flag(),
            "{}",
            c["name"].text()
        );
    }
    for c in all["needs"].list() {
        let sample = Sample {
            panes: sweep_panes(&c["panes"]),
            places: c["rules"]
                .object()
                .iter()
                .map(|(id, r)| {
                    (
                        id.clone(),
                        Placement {
                            rule: r.text().into(),
                            ..Placement::default()
                        },
                    )
                })
                .collect(),
            ..Sample::default()
        };
        let rows: Vec<Target> = c["rows"].list().iter().map(sweep_target).collect();
        assert_eq!(
            sample.needs_processes(&rows),
            c["want"].flag(),
            "{}",
            c["name"].text()
        );
    }
}

#[test]
fn records() {
    let row = |r: &Json| Target {
        id: r["id"].text().into(),
        host: r["host"].text().into(),
        cli: r["cli"].text().into(),
        pane: r["pane"].text().into(),
        session: r["session"].text().into(),
        server: r["tmux"].text().into(),
        name: r["name"].text().into(),
        log: r["log"].text().into(),
        process_name: r["processName"].text().into(),
        checkout: r["checkout"].text().into(),
        window: r["window"].number(),
        ..Target::default()
    };
    for c in cases("records.json") {
        let name = c["name"].text();
        let swept: Vec<Target> = c["rows"].list().iter().map(row).collect();
        let current: Vec<Target> = match &c["edited"] {
            Json::Null => swept.clone(),
            edited => edited.list().iter().map(row).collect(),
        };
        let places: BTreeMap<String, Placement> = c["places"]
            .object()
            .iter()
            .map(|(id, p)| {
                (
                    id.clone(),
                    Placement {
                        pane: p["pane"].text().into(),
                        session: p["session"].text().into(),
                        server: p["server"].text().into(),
                        rule: p["rule"].text().into(),
                    },
                )
            })
            .collect();
        let moves = plan_moves(&current, &swept, &places);
        for (i, t) in current.iter().enumerate() {
            let (pane, session, server) = match moves.get(&i) {
                Some(p) => (&p.pane, &p.session, &p.server),
                None => (&t.pane, &t.session, &t.server),
            };
            let want = &c["expect"][&t.id];
            assert_eq!(pane, want["pane"].text(), "{name}: {} pane", t.id);
            assert_eq!(session, want["session"].text(), "{name}: {} session", t.id);
            assert_eq!(server, want["tmux"].text(), "{name}: {} tmux", t.id);
        }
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
fn inventory() {
    use harnessdoctor_census::inventory::parse_inventory;
    for c in cases("inventory.json") {
        let name = c["name"].text();
        let raw = match &c["text"] {
            Json::Text(t) => t.clone(),
            _ => c["inventory"].raw(),
        };
        let got = parse_inventory(raw.as_bytes());
        let want = &c["want"];
        assert_eq!(got.is_err(), want["error"].flag(), "{name}: {got:?}");
        if let Ok(inv) = got {
            let ids: Vec<String> = inv.seats.iter().map(|t| t.id.clone()).collect();
            let want_ids: Vec<String> = want["ids"]
                .list()
                .iter()
                .map(|v| v.text().to_string())
                .collect();
            assert_eq!(ids, want_ids, "{name}");
            assert_eq!(inv.registered as i64, want["registered"].number(), "{name}");
        }
    }
}

#[test]
fn rows() {
    use harnessdoctor_census::inventory::write_rows;
    for c in cases("rows.json") {
        let name = c["name"].text();
        let got = write_rows(c["raw"].text(), c["key"].text(), c["rows"].text());
        let want = &c["want"];
        assert_eq!(got.is_err(), want["error"].flag(), "{name}: {got:?}");
        if let Ok(out) = got {
            assert_eq!(
                String::from_utf8(out).unwrap(),
                want["output"].text(),
                "{name}"
            );
        }
    }
}

#[test]
fn edit() {
    use harnessdoctor_census::inventory::edit_inventory;
    use std::os::unix::fs::PermissionsExt;
    let root = std::env::temp_dir().join(format!("hd-edit-{}", std::process::id()));
    for (n, c) in cases("edit.json").iter().enumerate() {
        let name = c["name"].text();
        let mut dir = root.join(n.to_string());
        std::fs::create_dir_all(&dir).unwrap();
        if c["nested"].flag() {
            dir = dir.join("made");
        }
        let path = dir.join("sessions.json");
        if let Json::Text(initial) = &c["initial"] {
            std::fs::write(&path, initial).unwrap();
            let mode = u32::from_str_radix(c["mode"].text(), 8).unwrap();
            std::fs::set_permissions(&path, std::fs::Permissions::from_mode(mode)).unwrap();
        }
        let mut seen = String::new();
        let got = edit_inventory(&path, |b| {
            seen = String::from_utf8(b.to_vec()).unwrap();
            match c["edit"].text() {
                "error" => Err("refused".into()),
                "replace" => Ok(Some(c["text"].text().as_bytes().to_vec())),
                _ => Ok(None),
            }
        });
        let want = &c["want"];
        assert_eq!(got.is_err(), want["error"].flag(), "{name}: {got:?}");
        assert_eq!(seen, want["seen"].text(), "{name}");
        match &want["file"] {
            Json::Text(f) => {
                assert_eq!(&std::fs::read_to_string(&path).unwrap(), f, "{name}");
                let mode = std::fs::metadata(&path).unwrap().permissions().mode() & 0o777;
                assert_eq!(format!("{mode:o}"), want["mode"].text(), "{name}");
            }
            _ => assert!(!path.exists(), "{name}: a file was made"),
        }
        if let Json::Text(m) = &want["dirmode"] {
            let mode = std::fs::metadata(&dir).unwrap().permissions().mode() & 0o777;
            assert_eq!(&format!("{mode:o}"), m, "{name}");
        }
    }
    let _ = std::fs::remove_dir_all(&root);
}

#[test]
fn edits_are_serialised() {
    use harnessdoctor_census::inventory::edit_inventory;
    let dir = std::env::temp_dir().join(format!("hd-lock-{}", std::process::id()));
    let path = dir.join("sessions.json");
    std::fs::create_dir_all(&dir).unwrap();
    std::fs::write(&path, "0\n").unwrap();
    let threads: Vec<_> = (0..4)
        .map(|_| {
            let path = path.clone();
            std::thread::spawn(move || {
                for _ in 0..25 {
                    edit_inventory(&path, |b| {
                        let n: u32 = String::from_utf8_lossy(b).trim().parse().unwrap();
                        Ok(Some(format!("{}\n", n + 1).into_bytes()))
                    })
                    .unwrap();
                }
            })
        })
        .collect();
    for t in threads {
        t.join().unwrap();
    }
    assert_eq!(std::fs::read_to_string(&path).unwrap(), "100\n");
    let _ = std::fs::remove_dir_all(&dir);
}

#[test]
fn gateways() {
    use harnessdoctor_census::gateways::recognise;
    for c in cases("gateways.json") {
        let table: Vec<Process> = c["processes"].list().iter().map(process).collect();
        let got: Vec<(i64, String, String, String)> = recognise(&table)
            .into_iter()
            .map(|g| (g.pid, g.kind.into(), g.role.into(), g.command))
            .collect();
        let want: Vec<(i64, String, String, String)> = c["want"]
            .list()
            .iter()
            .map(|w| {
                (
                    w["pid"].number(),
                    w["kind"].text().into(),
                    w["role"].text().into(),
                    w["command"].text().into(),
                )
            })
            .collect();
        assert_eq!(got, want, "{}", c["name"].text());
        // A secret in a command line is never carried into what is kept.
        for (_, _, _, command) in &got {
            assert!(
                !command.contains("SECRET") && !command.contains("hunter2"),
                "{command}"
            );
            assert!(!command.contains("--"), "{command}");
        }
    }
}

#[test]
fn gateway_facts() {
    use harnessdoctor_census::gateways::{hermes_facts, nanoclaw_containers};
    for c in cases("gateway-facts.json") {
        let name = c["name"].text();
        let want = &c["want"];
        match c["kind"].text() {
            "hermes" => {
                let got = hermes_facts(
                    c["pid_file"].text().as_bytes(),
                    c["state_file"].text().as_bytes(),
                    c["now"].number(),
                );
                let Some(g) = got else {
                    assert_eq!(want, &Json::Null, "{name}");
                    continue;
                };
                assert_ne!(want, &Json::Null, "{name}: facts where none were wanted");
                let opt_text = |j: &Json| match j {
                    Json::Text(t) => Some(t.clone()),
                    _ => None,
                };
                let opt_num = |j: &Json| match j {
                    Json::Number(n) => Some(*n),
                    _ => None,
                };
                assert_eq!(g.pid, opt_num(&want["pid"]), "{name} pid");
                assert_eq!(g.gateway_state, want["state"].text(), "{name} state");
                assert_eq!(
                    g.exit_reason,
                    opt_text(&want["exit_reason"]),
                    "{name} reason"
                );
                assert_eq!(
                    g.active_agents,
                    want["active_agents"].number(),
                    "{name} agents"
                );
                let plats: Vec<(String, String)> = want["platforms"]
                    .list()
                    .iter()
                    .map(|p| {
                        (
                            p.list()[0].text().to_string(),
                            p.list()[1].text().to_string(),
                        )
                    })
                    .collect();
                assert_eq!(g.platforms, plats, "{name} platforms");
                assert_eq!(g.home, opt_text(&want["home"]), "{name} home");
                assert_eq!(
                    g.heartbeat_age_s,
                    opt_num(&want["heartbeat_age_s"]),
                    "{name} age"
                );
                assert_eq!(g.stale, want["stale"].flag(), "{name} stale");
                // The command line in the pid file is never carried.
                assert!(!format!("{g:?}").contains("SECRET"), "{name}");
            }
            "containers" => {
                let got = nanoclaw_containers(c["listing"].text());
                let want: Vec<(String, i64, bool)> = want
                    .list()
                    .iter()
                    .map(|w| {
                        (
                            w["folder"].text().into(),
                            w["started_ms"].number(),
                            w["up"].flag(),
                        )
                    })
                    .collect();
                let got: Vec<(String, i64, bool)> = got
                    .into_iter()
                    .map(|c| (c.folder, c.started_ms, c.up))
                    .collect();
                assert_eq!(got, want, "{name}");
            }
            other => panic!("{name}: unknown kind {other}"),
        }
    }
}

#[test]
fn gateway_rows_are_json_with_no_command_line() {
    use harnessdoctor_census::gateways::{hermes_facts, recognise, row_json};
    let table = vec![Process {
        pid: 20,
        parent: 1,
        name: b"python3".to_vec(),
        args: [
            "python3",
            "/x/hermes",
            "gateway",
            "run",
            "--token",
            "SECRET",
        ]
        .iter()
        .map(|a| a.as_bytes().to_vec())
        .collect(),
        foreign: false,
    }];
    let g = &recognise(&table)[0];
    let facts = hermes_facts(
        b"{\"pid\":20,\"kind\":\"hermes-gateway\"}",
        b"{\"gateway_state\":\"running\",\"active_agents\":1,\"platforms\":{\"telegram\":{\"state\":\"connected\"}},\"updated_at\":\"2026-12-22T14:00:00Z\"}",
        1797948010,
    );
    let row = String::from_utf8(row_json(g, facts.as_ref(), 1797948010)).unwrap();
    assert_eq!(
        row,
        "{\n \"schema\": \"hd.fleet.gateway.v1\",\n \"kind\": \"hermes\",\n \"role\": \"gateway\",\n \"pid\": 20,\n \"command\": \"hermes gateway run\",\n \"at\": 1797948010,\n \"state\": \"running\",\n \"active_agents\": 1,\n \"platforms\": [\n  {\n   \"name\": \"telegram\",\n   \"state\": \"connected\"\n  }\n ],\n \"heartbeat_age_s\": 10\n}\n"
    );
    assert!(!row.contains("SECRET") && !row.contains("--token"));
}
