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

fn row(r: &Json) -> harnessdoctor_census::derive::Seat {
    use harnessdoctor_census::derive::{Mail, Seat};
    Seat {
        at: r["at"].number(),
        state: r["state"].text().to_string(),
        rule: r["rule"].text().to_string(),
        hash: r["hash"].text().to_string(),
        activity: r["activity"].number(),
        since: r["since"].number(),
        repeats: r["repeats"].number(),
        window: r["window"].number(),
        tokens: r["tokens"].number(),
        usage_at: r["usageAt"].number(),
        mail: match &r["mail"] {
            Json::Null => None,
            m => Some(Mail {
                unread: m["unread"].number(),
                pending: m["pending"].number(),
                oldest: m["oldest"].number(),
            }),
        },
    }
}

#[test]
fn derivation() {
    use harnessdoctor_census::derive::{derive, Config};
    for c in cases("derivation.json") {
        let config = Config {
            stale_seconds: c["config"]["staleSeconds"].number(),
            loop_samples: c["config"]["loopSamples"].number(),
            context_tokens: c["config"]["contextTokens"].number(),
            idle_seconds: c["config"]["idleSeconds"].number(),
            context_fraction: c["config"]["contextPercent"].number() as f64 / 100.0,
            mail_configured: c["config"]["mailConfigured"].flag(),
        };
        let got = derive(&row(&c["prev"]), row(&c["seat"]), &config);
        let want = &c["want"];
        let name = c["name"].text();
        assert_eq!(got.state, want["state"].text(), "{name}");
        assert_eq!(got.rule, want["rule"].text(), "{name}");
        assert_eq!(got.since, want["since"].number(), "{name}");
        assert_eq!(got.activity, want["activity"].number(), "{name}");
        assert_eq!(got.repeats, want["repeats"].number(), "{name}");
        assert_eq!(got.hash, want["hash"].text(), "{name}");
    }
}

/// The token, idle and unanswered-mail limits, run as the Go test runs them.
#[test]
fn flags() {
    use harnessdoctor_census::derive::{derive, Config, Mail, Seat};
    const AT: i64 = 1_800_000_000;
    for c in cases("flags.json") {
        let name = c["name"].text();
        let config = Config {
            stale_seconds: 1800,
            context_fraction: 0.85,
            loop_samples: 6,
            context_tokens: c["contextTokens"].number(),
            idle_seconds: c["idleSeconds"].number(),
            mail_configured: false,
        };
        let state = c["state"].text();
        let rule = match state {
            "idle-ok" => "prompt.ready",
            "working" => "turn.progress",
            other => panic!("{name}: no rule for {other}"),
        };
        let pending = c["pending"].number();
        let seat = Seat {
            at: AT,
            state: state.to_string(),
            rule: rule.to_string(),
            hash: "a".to_string(),
            activity: AT - c["idleFor"].number(),
            window: c["window"].number(),
            tokens: c["tokens"].number(),
            mail: Some(Mail {
                unread: 0,
                pending,
                oldest: if pending > 0 {
                    AT - c["mailAge"].number()
                } else {
                    0
                },
            }),
            ..Seat::default()
        };
        let got = derive(&Seat::default(), seat.clone(), &config);
        assert_eq!(got.state, c["expect"].text(), "{name}");
        assert_eq!(got.rule, c["rule"].text(), "{name}");
        if got.state == "idle-owing" {
            let since = AT - c["idleFor"].number().min(c["mailAge"].number());
            assert_eq!(got.since, since, "{name}: since");
            assert_eq!(derive(&got, seat, &config).since, since, "{name}: kept");
        }
    }
}
