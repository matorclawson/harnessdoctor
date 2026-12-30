//! `harnessdoctor observe` and `harnessdoctor fleet --json`: a read-only observer of
//! the coding-agent seats in tmux.

use std::collections::BTreeMap;
use std::io::Write;
use std::path::PathBuf;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use hd_watch::json::Json;
use hd_watch::slow::Slow;
use hd_watch::source;
use hd_watch::state::Observation;
use hd_watch::watch::{parse_duration, Look, Model, Seat, COOLDOWN};

pub const USAGE: &str = "usage:
  harnessdoctor observe [--interval 300s] [--classifier ollama|jev] [--jev-seat NAME]... [--ollama-url URL --model NAME] [--out FILE] [--once]
  harnessdoctor fleet --json [--classifier ollama|jev] [--jev-seat NAME]... [--ollama-url URL --model NAME]

watch looks at every tmux pane every 10 seconds (screen reflexes), every 30 seconds
(statistics and git), and asks the model, if one is given, about unclear or
claiming turns, on a worker of its own that the 10-second loop never waits for,
at most once an --interval (default 300s) for a seat, sooner (a minute) only for a
turn that claims to be done. It writes one
hd.seat.observation.v1 JSON object per line to --out, or to the standard output.
--classifier jev asks TypeSafe Jev (api.typesafe.ai, through /usr/bin/curl) in place
of an Ollama: the key is read from the file named by JEV_API_KEY_FILE (default
/etc/ac.zeo/apps/ac.zeo.harnessdoctor/jev-api-key, mode 0600) and given to curl on
its standard input. It is a hosted service, so it is opt-in for each seat: only a seat
named with --jev-seat NAME (as many as you like) is ever sent, and with none named the
command refuses to start. What is sent for a named seat is the host's own evidence
(git hashes, the shortstat, an unread count), a label that is not the seat's name, and
the last 2000 characters of its screen with secrets cut out by a best-effort filter;
the seat's name and the last commit's subject are not sent. Ollama stays the default
and keeps everything on the machine or its tailnet.
It only reads: it never types into a seat or changes one.";

struct Args {
    cmd: String,
    interval: u64,
    model: Option<Model>,
    out: Option<PathBuf>,
    once: bool,
    json: bool,
}

fn parse(args: &[String]) -> Result<Args, String> {
    let mut a = Args {
        cmd: String::new(),
        interval: COOLDOWN as u64,
        model: None,
        out: None,
        once: false,
        json: false,
    };
    let (mut url, mut name, mut classifier) = (None, None, "ollama".to_string());
    let mut jev_seats: Vec<String> = Vec::new();
    let mut it = args.iter();
    a.cmd = it.next().cloned().ok_or("no command")?;
    while let Some(f) = it.next() {
        let mut value = || it.next().cloned().ok_or(format!("{f} needs a value"));
        match f.as_str() {
            "--interval" => {
                a.interval = parse_duration(&value()?).ok_or("--interval is not a duration")?
            }
            "--ollama-url" => url = Some(value()?),
            "--model" => name = Some(value()?),
            "--classifier" => classifier = value()?,
            "--jev-seat" => jev_seats.push(value()?),
            "--out" => a.out = Some(PathBuf::from(value()?)),
            "--once" => a.once = true,
            "--json" => a.json = true,
            other => return Err(format!("unknown option {other}")),
        }
    }
    if !matches!(classifier.as_str(), "ollama" | "jev") {
        return Err("--classifier is ollama or jev".into());
    }
    if classifier != "jev" && !jev_seats.is_empty() {
        return Err("--jev-seat only goes with --classifier jev".into());
    }
    if classifier == "jev" {
        if url.is_some() || name.is_some() {
            return Err("--classifier jev takes no --ollama-url or --model".into());
        }
        if jev_seats.is_empty() {
            return Err("--classifier jev sends to a hosted service, so each seat that may be sent must be named: add --jev-seat NAME".into());
        }
        let mut jev = hd_watch::jev::Jev::from_env();
        jev.seats = jev_seats;
        hd_watch::jev::check(&jev)?;
        a.model = Some(Model {
            url: String::new(),
            model: hd_watch::jev::MODEL.into(),
            timeout: Duration::from_secs(hd_watch::jev::MAX_TIME),
            jev: Some(jev),
        });
        return Ok(a);
    }
    a.model = match (url, name) {
        (Some(url), Some(model)) => Some(Model {
            url,
            model,
            timeout: Duration::from_secs(30),
            jev: None,
        }),
        (None, None) => None,
        _ => return Err("--ollama-url and --model go together".into()),
    };
    Ok(a)
}

fn now() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_or(0, |d| d.as_secs() as i64)
}

type Conns = Option<source::Connections>;

fn look_at<'a>(pane: &'a source::Pane, screen: &'a str, tick: u64, conns: &Conns) -> Look<'a> {
    let home = std::env::var_os("HOME")
        .map(PathBuf::from)
        .unwrap_or_default();
    Look {
        seat: &pane.session,
        screen,
        dead: pane.dead,
        truth: source::git_truth(&pane.path),
        log_flat: source::logs_flat(&home, Duration::from_secs(90), SystemTime::now()),
        dead_conns: conns
            .as_ref()
            .map(|(ps, held)| source::dead_connections(pane.pid, ps, held)),
        at_shell: pane.at_shell(),
        at_harness: pane.at_harness(),
        command: &pane.command,
        now: now(),
        tier2_due: tick % 3 == 2,
    }
}

/// One look at every pane: what is seen of each, or why it could not be seen.
fn sweep(
    seats: &mut BTreeMap<String, Seat>,
    slow: Option<&Slow>,
    cooldown: i64,
    tick: u64,
) -> Result<Vec<Result<Observation, String>>, String> {
    let mut out = Vec::new();
    // Read once a sweep, and only when tier 2 is due: it is the slower look.
    let conns = if tick % 3 == 2 {
        source::read_connections()
    } else {
        None
    };
    for pane in source::list_panes()? {
        let screen = if pane.dead {
            Ok(String::new())
        } else {
            source::capture(&pane.id)
        };
        out.push(match screen {
            Ok(screen) => {
                let seat = seats
                    .entry(pane.id.clone())
                    .or_insert_with(|| Seat::new(cooldown));
                Ok(seat.observe(&look_at(&pane, &screen, tick, &conns), &pane.id, slow))
            }
            // A screen that could not be read is not an idle one.
            Err(e) => Err(error_line(&pane.session, &e)),
        });
    }
    Ok(out)
}

fn error_line(seat: &str, why: &str) -> String {
    Json::Obj(vec![
        ("schema".into(), Json::Str("hd.seat.error.v1".into())),
        ("seat".into(), Json::Str(seat.into())),
        ("at".into(), Json::Num(now() as f64)),
        ("error".into(), Json::Str(why.into())),
    ])
    .encode()
}

pub fn run(args: Vec<String>) {
    let a = match parse(&args) {
        Ok(a) => a,
        Err(e) => {
            eprintln!("harnessdoctor observe: {e}\n{USAGE}");
            std::process::exit(2);
        }
    };
    let mut seats: BTreeMap<String, Seat> = BTreeMap::new();
    match a.cmd.as_str() {
        "fleet-status" => {
            if !a.json {
                eprintln!("harnessdoctor observe: fleet-status needs --json\n{USAGE}");
                std::process::exit(2);
            }
            // Two looks, a few seconds apart: one look cannot tell a screen that
            // is changing from one that is still. The second is reported.
            let first = sweep(&mut seats, None, COOLDOWN, 0);
            if first.is_ok() {
                std::thread::sleep(Duration::from_secs(3));
            }
            // The model is not asked of a one-shot look: it would have to be waited for.
            match first.and_then(|_| sweep(&mut seats, None, COOLDOWN, 2)) {
                Ok(obs) => {
                    let ok: Vec<Json> = obs
                        .iter()
                        .filter_map(|o| o.as_ref().ok())
                        .map(Observation::to_json)
                        .collect();
                    let bad: Vec<Json> = obs
                        .iter()
                        .filter_map(|o| o.as_ref().err())
                        .filter_map(|e| hd_watch::json::parse(e))
                        .collect();
                    let all = Json::Obj(vec![
                        ("observations".into(), Json::Arr(ok)),
                        ("errors".into(), Json::Arr(bad)),
                    ]);
                    println!("{}", all.encode());
                }
                Err(e) => {
                    eprintln!("harnessdoctor observe: {e}");
                    std::process::exit(1);
                }
            }
        }
        "watch" => {
            let mut sink: Box<dyn Write> = match &a.out {
                Some(p) => match std::fs::OpenOptions::new()
                    .create(true)
                    .append(true)
                    .open(p)
                {
                    Ok(f) => Box::new(f),
                    Err(e) => {
                        eprintln!("harnessdoctor observe: {}: {e}", p.display());
                        std::process::exit(1);
                    }
                },
                None => Box::new(std::io::stdout()),
            };
            // The model has a worker of its own: a look at the panes never waits for it.
            let slow = a.model.map(|m| {
                Slow::start(Model {
                    timeout: Duration::from_secs(60),
                    ..m
                })
            });
            for tick in 0u64.. {
                match sweep(&mut seats, slow.as_ref(), a.interval as i64, tick) {
                    Ok(obs) => {
                        for o in obs {
                            let _ = writeln!(sink, "{}", o.map_or_else(|e| e, |o| o.ndjson()));
                        }
                        let _ = sink.flush();
                    }
                    Err(e) => eprintln!("harnessdoctor observe: {e}"),
                }
                if a.once {
                    break;
                }
                std::thread::sleep(Duration::from_secs(10));
            }
        }
        _ => {
            eprintln!("{USAGE}");
            std::process::exit(2);
        }
    }
}
