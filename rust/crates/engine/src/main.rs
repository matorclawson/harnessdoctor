#![forbid(unsafe_code)]
mod agent;
mod alerts;
mod auth;
mod collect;
mod control;
mod evidence;
mod facts;
mod github;
mod history;
mod install;
mod legacy;
mod observe;
mod oidc;
mod process;
mod relay;
mod release;
mod repo;
mod server;
mod summary;
use serde_json::{json, Value};
use std::{
    env, fs,
    io::{self, Read, Write},
    os::unix::fs::OpenOptionsExt,
    path::{Path, PathBuf},
    sync::{Arc, Condvar, Mutex},
    thread,
    time::{Duration, Instant, SystemTime, UNIX_EPOCH},
};
type ResultHD<T> = Result<T, Box<dyn std::error::Error>>;

fn now() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs() as i64
}
fn atomic(path: &Path, data: &[u8]) -> io::Result<()> {
    let dir = path
        .parent()
        .filter(|p| !p.as_os_str().is_empty())
        .unwrap_or(Path::new("."));
    use std::os::unix::fs::DirBuilderExt;
    fs::DirBuilder::new()
        .recursive(true)
        .mode(0o700)
        .create(dir)?;
    let temp = dir.join(format!(
        ".hd-{}-{}",
        std::process::id(),
        path.file_name().unwrap().to_string_lossy()
    ));
    let mut f = fs::OpenOptions::new()
        .create_new(true)
        .mode(0o600)
        .write(true)
        .open(&temp)?;
    let result = (|| {
        f.write_all(data)?;
        f.sync_all()?;
        fs::rename(&temp, path)?;
        fs::File::open(dir)?.sync_all()
    })();
    if result.is_err() {
        let _ = fs::remove_file(temp);
    }
    result
}
fn config(path: &Path) -> ResultHD<Value> {
    parse_config(&fs::read(path)?)
}
fn parse_config(bytes: &[u8]) -> ResultHD<Value> {
    harnessdoctor_census::inventory::load(bytes)?;
    harnessdoctor_census::inventory::logs(&bytes)?;
    let v: Value = serde_json::from_slice(&bytes)?;
    for key in ["repositories", "repositoryRoots", "RepositoryRoots"] {
        if let Some(a) = v.get(key) {
            if !a.as_array().is_some_and(|a| {
                a.iter()
                    .all(|x| x.as_str().is_some_and(|p| Path::new(p).is_absolute()))
            }) {
                return Err(format!("{key} requires absolute paths").into());
            }
        }
    }
    Ok(v)
}
fn lock(path: &Path) -> ResultHD<fs::File> {
    if let Some(dir) = path.parent() {
        use std::os::unix::fs::DirBuilderExt;
        fs::DirBuilder::new()
            .recursive(true)
            .mode(0o700)
            .create(dir)?;
    }
    let mut name = path.as_os_str().to_owned();
    name.push(".lock");
    let guard = fs::OpenOptions::new()
        .write(true)
        .create(true)
        .truncate(false)
        .mode(0o600)
        .open(name)?;
    guard.try_lock()?;
    Ok(guard)
}
fn register(path: &Path, get: impl Fn(&str) -> Option<String>) -> ResultHD<()> {
    let _lock = lock(path)?;
    let mut v = if path.try_exists()? {
        config(path)?
    } else {
        json!({"sessions":[],"staleSeconds":300,"loopSamples":6,"contextFraction":0.85,"alertSeconds":120})
    };
    let pane = get("--pane")
        .or_else(|| env::var("TMUX_PANE").ok())
        .ok_or("use --pane %N")?;
    let id = get("--id").unwrap_or_else(|| format!("pane-{}", pane.trim_start_matches('%')));
    let h = get("--harness").ok_or("use --harness NAME")?;
    let cli = match h.as_str() {
        "codex" => "Codex",
        "claude-code" => "Claude Code",
        other => other,
    };
    let key = if v.get("seats").is_some() {
        "seats"
    } else {
        "sessions"
    };
    let list = v[key].as_array_mut().ok_or("expected session list")?;
    let mut row =
        json!({"id":id,"cli":cli,"host":get("--host").unwrap_or("local".into()),"pane":pane});
    if let Some(log) = get("--log") {
        row["log"] = json!(log)
    }
    let state = if list.iter().any(|r| {
        r["id"] == id
            && r["pane"] == pane
            && r["host"] == row["host"]
            && r["cli"] == cli
            && (row["log"].is_null() || row["log"] == r["log"])
    }) {
        "already_registered"
    } else {
        if list.iter().any(|r| r["id"] == id || r["pane"] == pane) {
            return Err("registration collision".into());
        }
        list.push(row);
        let data = serde_json::to_vec_pretty(&v)?;
        harnessdoctor_census::inventory::load(&data)?;
        atomic(path, &data)?;
        "registered"
    };
    println!(
        "{}",
        json!({"id":id,"state":state,"page":format!("/sessions/{id}"),"api":format!("/api/sessions/{id}")})
    );
    Ok(())
}
fn discovery() -> Value {
    agent::catalog()
}
fn run() -> ResultHD<()> {
    let mut args: Vec<_> = env::args().skip(1).collect();
    if matches!(
        args.first().map(String::as_str),
        Some("--version" | "version")
    ) {
        println!(
            "{}",
            json!({"version":env!("CARGO_PKG_VERSION"),"database":"dostoevsky-core"})
        );
        return Ok(());
    }
    match args.first().map(String::as_str) {
        Some("serve") => args[0] = "server".into(),
        Some("fleet-status") => args[0] = "fleet".into(),
        _ => {}
    }
    if let [role, op, tail @ ..] = args.as_slice() {
        if matches!(
            (role.as_str(), op.as_str()),
            ("reader", "pair" | "board") | ("collector", "pair")
        ) {
            return relay::pairing::command(role, op, tail);
        }
    }
    if args.first().is_some_and(|k| k == "help") {
        return agent::help(args.get(1).map(String::as_str));
    }
    if args.iter().any(|k| k == "--help" || k == "-h") {
        return agent::help(
            args.first()
                .filter(|k| !k.starts_with('-'))
                .map(String::as_str),
        );
    }
    if args
        .first()
        .is_some_and(|k| matches!(k.as_str(), "observe" | "fleet"))
    {
        if args[0] == "fleet" {
            args[0] = "fleet-status".into();
            if !args.iter().any(|k| k == "--json") {
                args.push("--json".into())
            }
        } else {
            args[0] = "watch".into()
        }
        observe::run(args);
        return Ok(());
    }
    if args.first().is_some_and(|k| k == "census") {
        let tail = env::args_os().skip(2).collect::<Vec<_>>();
        std::process::exit(harnessdoctor_census::command::run(
            &tail,
            &mut io::stdout(),
            &mut io::stderr(),
        ) as i32)
    }
    if args.first().is_some_and(|s| s == "--json") && args.len() == 1 {
        return Err("missing option command".into());
    }
    args.retain(|k| k != "--json");
    let first = args.first().map(String::as_str).unwrap_or("");
    let explicit = !first.is_empty() && !first.starts_with('-');
    let cmd = match first {
        "server" => "serve",
        "status" => "sessions",
        _ if !explicit => "serve",
        _ => first,
    };
    match cmd {
        "paths" | "install" | "upgrade" | "migrate-paths" | "storage" => {
            return agent::manage(cmd, &args[1..])
        }
        "github" | "login" | "logout" | "brief" | "health" | "sessions" | "attention" | "watch"
        | "doctor" => return agent::read(cmd, &args[1..]),
        "repositories" if args.get(1).is_none_or(|s| s.starts_with('-')) => {
            return agent::read(cmd, &args[1..])
        }
        _ => {}
    }
    let allowed = match cmd {
        "serve" | "collector" | "once" => &[
            "--config",
            "--port",
            "--profile",
            "--interval-ms",
            "--history",
            "--owner",
            "--legacy-owner",
            "--tls-cert",
            "--tls-key",
            "--bind",
            "--allow-host",
            "--oidc",
        ][..],
        "register" => &["--config", "--pane", "--harness", "--id", "--host", "--log"],
        "status" | "repositories" => &["--port", "--id", "--config"],
        "keygen" => &["--key"],
        "import-journal" => &["--from", "--history"],
        "discover" => &[],
        _ => return Err("unknown command, see --help".into()),
    };
    let mut flags = std::collections::BTreeMap::new();
    let mut demo = false;
    let action = args
        .get(1)
        .filter(|s| cmd == "repositories" && !s.starts_with('-'));
    let mut rest = args
        .iter()
        .skip(usize::from(explicit) + usize::from(action.is_some()));
    while let Some(arg) = rest.next() {
        if matches!(arg.as_str(), "--demo" | "-demo") && cmd == "serve" {
            demo = true;
            continue;
        }
        if arg == "--json" && matches!(cmd, "status" | "repositories") {
            continue;
        }
        if !allowed.contains(&arg.as_str()) && !(cmd == "collector" && arg == "--outbox-bytes") {
            return Err(format!("unsupported option {arg}").into());
        }
        let value = rest
            .next()
            .filter(|v| !v.starts_with("--"))
            .ok_or("missing option value")?;
        if flags.insert(arg.as_str(), value.clone()).is_some() {
            return Err("duplicate option".into());
        }
    }
    let get = |key: &str| flags.get(key).cloned();
    let limit = get("--outbox-bytes")
        .map(|n| {
            n.parse::<u64>()
                .ok()
                .filter(|v| *v > 0 && *v <= i64::MAX as u64)
                .ok_or("invalid --outbox-bytes: expected positive integer")
        })
        .transpose()?;
    let layout = install::Layout::new(
        if cmd == "collector" {
            "collector"
        } else {
            "server"
        },
        install::system(),
    )?;
    let mut compat_profile = None;
    let path = if let Some(p) = get("--config") {
        PathBuf::from(p)
    } else if demo {
        layout.config.clone()
    } else {
        let primary = layout.read_config()?;
        if !primary.try_exists()? && !layout.system && matches!(cmd, "once" | "collector" | "serve")
        {
            if let Some(dir) = env::var_os("HARNESSDOCTOR_CONFIG_DIR").filter(|x| !x.is_empty()) {
                let dir = PathBuf::from(dir);
                if !dir.is_absolute() {
                    return Err("invalid HARNESSDOCTOR_CONFIG_DIR: require absolute path".into());
                }
                let mut inventory = dir.join("sessions.json");
                if !inventory.try_exists()? {
                    inventory = dir.join("seats.json");
                }
                if !inventory.is_file() {
                    return Err(
                        "invalid HARNESSDOCTOR_CONFIG_DIR: sessions.json or seats.json required"
                            .into(),
                    );
                }
                eprintln!("Deprecated HARNESSDOCTOR_CONFIG_DIR read. Use harnessdoctor migrate-paths for supported role homes and re-enroll Go devices.");
                compat_profile = Some(dir.join("collector.json"));
                inventory
            } else {
                primary
            }
        } else {
            primary
        }
    };
    let legacy = path == layout.old.join("sessions.json");
    if legacy && (cmd == "register" || action.is_some() || cmd == "collector") {
        return Err("use harnessdoctor migrate-paths before writing legacy state".into());
    }
    if matches!(cmd, "collector" | "serve") && rustix::process::geteuid().is_root() {
        return Err("refusing to run a service as root".into());
    }
    if install::system() && matches!(cmd, "collector" | "serve") {
        return Err("production activation blocked for this source candidate".into());
    }
    let port = get("--port").unwrap_or("8812".into()).parse::<u16>()?;
    if port == 0 {
        return Err("port must be positive".into());
    }
    if let Some(action) = action {
        return repo::command(&path, action);
    }
    match cmd {
        "import-journal" => {
            let from = get("--from").ok_or("use --from journal.v1")?;
            let to = get("--history").ok_or("use --history NEW_PATH")?;
            return legacy::import(Path::new(&from), Path::new(&to));
        }
        "keygen" => return relay::keygen(Path::new(&get("--key").ok_or("use --key PATH")?)),
        "discover" => {
            let contract = discovery();
            println!("{contract}");
            return Ok(());
        }
        "register" => return register(&path, get),

        _ => {}
    }
    let interval = Duration::from_millis(
        get("--interval-ms")
            .unwrap_or("1000".into())
            .parse::<u64>()?
            .clamp(250, 60000),
    );
    if !demo && cmd == "serve" && !path.try_exists()? && get("--config").is_none() {
        let _guard = lock(&path)?;
        if !path.try_exists()? {
            atomic(&path,br#"{"sessions":[],"staleSeconds":300,"loopSamples":6,"contextFraction":0.85,"alertSeconds":120}"#)?;
        }
    }
    let mut cfg = if demo { json!({}) } else { config(&path)? };
    let mut probe = collect::Probe::new()?;
    let once = cmd == "once";
    let serving = !once && cmd != "collector";
    let mut profile_path = get("--profile").map(PathBuf::from);
    if cmd == "collector" && profile_path.is_none() && cfg["relay"].is_null() {
        if let Some(file) = compat_profile.or_else(|| {
            env::var_os("HARNESSDOCTOR_CONFIG_DIR")
                .filter(|x| !x.is_empty() && get("--config").is_some())
                .map(|x| PathBuf::from(x).join("collector.json"))
        }) {
            use std::os::unix::fs::MetadataExt;
            let meta = fs::symlink_metadata(&file)?;
            if !file.is_absolute()
                || !meta.is_file()
                || meta.mode() & 0o077 != 0
                || meta.uid() != rustix::process::geteuid().as_raw()
            {
                return Err("invalid collector.json: expected private owned profile".into());
            }
            profile_path = Some(file);
        }
    }
    let profile: Value = if let Some(file) = profile_path {
        let value: Value = serde_json::from_slice(&fs::read(file)?)?;
        if cmd != "collector" || value["role"] != "collector" || !cfg["relay"].is_null() {
            return Err("expected native collector profile without inline relay. Re-enroll Go devices with harnessdoctor collector pair".into());
        }
        value
    } else {
        cfg["relay"].clone()
    };
    let mut sender = if cmd == "collector" && !profile.is_null() {
        Some(relay::Sender::start(&profile, limit.unwrap_or(64 << 20))?)
    } else {
        if limit.is_some() {
            return Err("invalid --outbox-bytes without a relay".into());
        }
        None
    };
    let mut history = history::History::start(
        ((serving || (sender.is_some() && get("--history").is_some())) && !demo && !legacy).then(
            || {
                get("--history")
                    .map(PathBuf::from)
                    .unwrap_or_else(|| layout.state.join("observations"))
            },
        ),
        &cfg,
    )?;
    let fleet = if serving && !legacy && !cfg["receiver"].is_null() {
        Some(Arc::new(relay::Fleet::start(
            &cfg["receiver"],
            history.feed.clone(),
            &mut history.peers,
        )?))
    } else {
        None
    };
    let mut http = if serving {
        let owner = auth::Owner::open(
            get("--owner").map(Into::into),
            get("--legacy-owner").map(Into::into),
        )?;
        let tls = match (get("--tls-cert"), get("--tls-key")) {
            (None, None) => None,
            (Some(c), Some(k)) => Some((c, k)),
            _ => return Err("provide both TLS options".into()),
        };
        Some((owner, tls))
    } else {
        None
    };
    let repos = Arc::new(repo::Inventory::default());
    let current = Arc::new(Mutex::new(cfg.clone()));
    if !demo && !once {
        let r = repos.clone();
        let c = current.clone();
        thread::spawn(move || repo::worker(c, r));
    }
    if serving && !demo && !legacy && cfg["github"]["owners"].is_object() {
        if get("--owner").is_none() {
            return Err("GitHub collection requires owner authentication".into());
        }
        github::start(&cfg, history.feed.clone())?;
    }
    let mut alerts = None;
    let mut control = control::Control::new();
    let mut dirty = None;
    let mut cached = Vec::<Value>::new();
    let mut last_repos = 0;
    let mut links = repo::Links::default();
    let mut indexed = false;
    let mut public_repos = Value::Null;
    let mut last_board = Instant::now();
    let mut valid_bytes = None;
    loop {
        let start = Instant::now();
        let mut invalid = false;
        if !demo && !once {
            match fs::read(&path)
                .map_err(Into::into)
                .and_then(|bytes| -> ResultHD<Option<Value>> {
                    if valid_bytes.as_ref() == Some(&bytes) {
                        return Ok(None);
                    }
                    let next = parse_config(&bytes)?;
                    valid_bytes = Some(bytes);
                    Ok(Some(next))
                }) {
                Ok(None) => (),
                Ok(Some(next)) => {
                    if next != cfg {
                        if cfg.get("alertSink") != next.get("alertSink")
                            || cfg["github"]["owners"] != next["github"]["owners"]
                        {
                            return Err("alert or GitHub routing changed, restart required".into());
                        }
                        cfg = next;
                        probe.invalidate();
                        indexed = false;
                        control = control::Control::new();
                        dirty = None;
                        *current.lock().unwrap() = cfg.clone();
                    }
                }
                Err(_) => invalid = true,
            }
        }
        if let Some(s) = &mut sender {
            if !invalid {
                s.activity(&cfg, &profile)
            }
            s.consent(
                !invalid && cfg["scanRepositories"] == true,
                cfg["sharePaths"] == true,
            );
        }
        let local = cfg["discover"] == true
            || ["sessions", "seats"]
                .iter()
                .any(|k| cfg[*k].as_array().is_some_and(|v| !v.is_empty()));
        let event_mode = !demo && !once && local && cfg["controlSession"] != false;
        let inventory = repos.generation();
        let stable = event_mode && !invalid && last_repos == inventory;
        let idle = dirty.as_ref().is_some_and(control::Dirty::is_empty);
        if stable && indexed && idle && (sender.is_some() || last_board.elapsed() < interval) {
            if let Some(tx) = sender.as_mut() {
                tx.heartbeat()?
            }
            dirty = control.wait(&cfg, interval);
            continue;
        }
        last_board = Instant::now();
        let partial = dirty
            .as_ref()
            .filter(|_| stable && indexed && (!idle || serving));
        let delta = partial.is_some() && sender.is_some();
        last_repos = inventory;
        let mut board = if demo {
            history::demo()
        } else {
            let mut b = probe.sample(&cfg, partial, &mut control)?;
            if partial.is_none() {
                b["repositories"] = if cfg["scanRepositories"] != true {
                    json!([])
                } else {
                    Value::Array(if once { repo::scan(&cfg) } else { repos.read() })
                };
                links.rebuild(&b);
                indexed = event_mode
                    && cfg["discover"] != true
                    && cfg["seats"].as_array().is_none_or(Vec::is_empty)
                    && cfg["sessions"].as_array().is_some_and(|rows| {
                        let samples = b["sessions"].as_array().unwrap();
                        rows.len() == samples.len()
                            && rows.iter().zip(samples).all(|(a, b)| {
                                a["id"] == b["ID"]
                                    && a["pane"].is_string()
                                    && a["pane"] == b["Pane"]
                            })
                    });
            }
            b
        };
        if invalid {
            board["warnings"]
                .as_array_mut()
                .unwrap()
                .push(json!("Inventory invalid • using last valid settings"));
        }
        board["scanning"] = json!(demo || cfg["scanRepositories"] == true);
        if board["scanning"] == false {
            board["repositories"] = json!([])
        }
        links.apply(&mut board);
        if !demo {
            probe.inspect(&mut board)
        }
        if !demo {
            repo::privacy(
                &mut board,
                cfg["scanRepositories"] == true && cfg["sharePaths"] == true,
            );
        }

        if !demo {
            probe.committed(&board);
        }
        // Only complete board consumers need materialization. Never cache raw paths here.
        if event_mode && sender.is_none() && indexed {
            if partial.is_some() {
                let mut updates: std::collections::HashMap<_, _> = board["sessions"]
                    .as_array_mut()
                    .unwrap()
                    .drain(..)
                    .map(|v| (v["ID"].as_str().unwrap().to_owned(), v))
                    .collect();
                for row in &mut cached {
                    if let Some(v) = updates.remove(row["ID"].as_str().unwrap()) {
                        *row = v
                    }
                }
                board["sessions"] = Value::Array(cached.clone());
                board["repositories"] = public_repos.clone();
            } else {
                cached = board["sessions"].as_array().unwrap().clone();
                public_repos = board["repositories"].clone();
            }
        }
        if let Some(f) = &fleet {
            f.merge(&mut board, &mut history)?;
        }
        board["demo"] = json!(demo);
        board["at"] = json!(now());
        board["intervalMs"] = json!(interval.as_millis() as u64);
        board["sampleMs"] = json!(start.elapsed().as_millis() as u64);
        if serving || sender.is_none() {
            history.update(&mut board)?;
        } else if get("--history").is_some() {
            history.record(&mut board, false, delta)?;
        }

        if let Some((owner, tls)) = http.take() {
            server::start(
                port,
                history.feed.clone(),
                owner,
                fleet.clone(),
                tls,
                get("--bind"),
                get("--allow-host"),
                get("--oidc"),
            )?
        }
        if serving && !demo && !legacy && alerts.is_none() && cfg.get("alertSink").is_some() {
            alerts = alerts::Alerts::start(&cfg, &mut history.peers)?;
        }
        if let Some(a) = alerts.as_mut() {
            a.observe(&board)?;
        }
        if let Some(s) = &mut sender {
            if !s.publish(&board, delta)? {
                indexed = false;
            }
        } else if !serving {
            println!("{board}");
            if once {
                return Ok(());
            }
        }
        if event_mode {
            dirty = control.wait(&cfg, interval)
        } else {
            thread::sleep(interval.saturating_sub(start.elapsed()));
        }
    }
}
fn main() {
    if let Err(e) = run() {
        let message = e.to_string();
        let (code, kind, next) = match message.as_str() {
            "authentication required" => (
                3,
                "auth_required",
                "Supply --session-file from an authenticated session",
            ),
            "resource missing" => (4, "not_found", "harnessdoctor sessions"),
            "cursor expired" => (5, "cursor_expired", "harnessdoctor sessions"),
            "cursor ahead" => (5, "cursor_ahead", "harnessdoctor sessions"),
            "retained read failed" => (
                6,
                "retained_read_failed",
                "Retry the same cursor after checking storage",
            ),
            "monitor unavailable" => (6, "unavailable", "harnessdoctor doctor"),
            m if [
                "invalid ",
                "unknown ",
                "unsupported ",
                "missing option",
                "duplicate ",
                "use ",
            ]
            .iter()
            .any(|s| m.starts_with(s)) =>
            {
                (2, "invalid_request", "harnessdoctor discover")
            }
            _ => (1, "runtime", "harnessdoctor doctor"),
        };
        eprintln!(
            "{}",
            json!({"error":message,"code":kind,"retryable":code==6,"next":next})
        );
        std::process::exit(code)
    }
}
