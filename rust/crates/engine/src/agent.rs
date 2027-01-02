use super::*;
use std::collections::BTreeMap;
use std::os::unix::fs::{MetadataExt, PermissionsExt};
type Flags = BTreeMap<String, String>;
const COMMANDS:&[(&str,&str,&str)]=&[
 ("discover","Print machine-readable command catalog",""),
 ("brief","Summarize harnesses and repositories with next commands","[--limit N]"),
 ("login","Read owner password from a pipe and create a private session file","--user NAME --session-file NEW_FILE [--port N] [--ca CERT]"),
 ("logout","Revoke this session and remove its token file","--session-file FILE [--port N] [--ca CERT]"),
 ("doctor","Check installation, tools and monitor availability","[--port N]"),
 ("sessions","List current rows or select one with history","[--id ID] [--state STATE] [--host HOST] [--limit N]"),
 ("attention","List sessions needing attention","[--host HOST] [--limit N]"),
 ("watch","Follow session changes as NDJSON","[--cursor N] [--once] [--id ID]"),
 ("repositories","Read repositories or change local scan consent","[on|off|share-paths|check] [--config FILE]"),
 ("github","List owner repositories, PR age, CI and freshness","[--port N]"),
 ("health","Read freshness, version and storage","[--port N]"),
 ("register","Register a pane idempotently","--harness NAME [--pane %N] [--id ID] [--config FILE] [--host HOST] [--log FILE]"),
 ("census","Inspect local harnesses or compare inventory","[--socket PATH] [--compare FILE] [--expect NAME=RUNNER] [--tmux-socket PATH] [--show-logs] [--emails]"),
 ("once","Read a single local snapshot","[--config FILE]"),
 ("observe","Observe local pane evidence as NDJSON","[--once] [--out FILE] [--interval 300s]"),
 ("fleet","Two-sample local fleet report","[--json]"),
 ("server","Start the dashboard","[--demo] [--port N] [--config FILE] [--history DIR] [--interval-ms N] [--owner FILE] [--legacy-owner DIR] [--tls-cert FILE --tls-key FILE] [--bind IP --allow-host AUTHORITY] [--oidc FILE]"),
 ("reader","Pair or read a signed board","pair --profile FILE --server ORIGIN --id ID [--ca FILE] | board --profile FILE"),
 ("collector","Enroll or start a collector","pair --profile FILE --server ORIGIN --id ID [--ca FILE] | [--profile FILE] [--config FILE] [--history DIR] [--interval-ms N] [--outbox-bytes N]"),
 ("keygen","Generate a private device key","--key FILE"),
 ("storage","Inspect a stopped store or migrate an alpha.2 file","inspect --history DIR | import-go --from FILE --history NEW_DIR | migrate --from FILE --history NEW_DIR [--topic seat-observations|received|outbox]"),
 ("import-journal","Extract transitions from a Go journal","--from FILE --history NEW_FILE"),
 ("paths","Show install paths without writing","[--service server|collector]"),
 ("status","Read session status","[--id ID]"),
 ("install","Inspect a signed release and request a deployment plan","--dry-run [--system] [--bundle DIR]"),
 ("upgrade","Verify signed artifacts. Activation requires Nonlinear","--dry-run --bundle DIR [--system]"),
 ("migrate-paths","Copy legacy user data after stopping writers","[--service server|collector] [--dry-run]"),
];
pub fn catalog() -> Value {
    let actions = COMMANDS.iter().map(|x| x.0).collect::<Vec<_>>();
    let commands=COMMANDS.iter().map(|(name,description,usage)|json!({"name":name,"description":description,"arguments":usage,"output":match *name{"watch"|"observe"|"collector"=>"ndjson","server"=>"service","keygen"=>"hex","census"=>"native",_=>"json"}})).collect::<Vec<_>>();
    json!({"schema":2,"version":env!("CARGO_PKG_VERSION"),"binary":"harnessdoctor","actions":actions,"commands":commands,"aliases":{"serve":"server","status":"sessions","fleet-status":"fleet"},"harnesses":["codex","claude-code","agy","none","custom"],"stream":"/api/stream","database":"dostoevsky-core","clientOptions":["--port","--ca","--session-file"],"services":["ac.zeo.harnessdoctor.server","ac.zeo.harnessdoctor.collector"],"exit":{"0":"success","1":"runtime error","2":"invalid request","3":"authentication required","4":"resource missing","5":"cursor expired","6":"monitor unavailable"},"start":["harnessdoctor doctor","harnessdoctor attention","harnessdoctor watch --once"]})
}
pub fn help(name: Option<&str>) -> ResultHD<()> {
    let mut found = false;
    for (cmd, desc, args) in COMMANDS {
        if name.is_none_or(|s| s == *cmd) {
            println!("harnessdoctor {cmd} {args}\n    {desc}");
            found = true;
        }
    }
    if !found {
        return Err("unknown command".into());
    }
    if matches!(name, Some("observe" | "fleet")) {
        println!("{}", observe::USAGE)
    }
    println!("Read commands accept --json. Remote reads use loopback and accept --port N, --session-file FILE and --ca CERT for HTTPS. Run harnessdoctor discover for the JSON catalog.");
    Ok(())
}
fn parse(args: &[String], allowed: &[&str]) -> ResultHD<Flags> {
    let mut f = Flags::new();
    let mut it = args.iter();
    while let Some(k) = it.next() {
        if !allowed.contains(&k.as_str()) || f.contains_key(k) {
            return Err(format!("invalid option {k}").into());
        }
        let v = if matches!(k.as_str(), "--once" | "--system" | "--dry-run") {
            "true".into()
        } else {
            it.next()
                .filter(|v| !v.starts_with("--"))
                .ok_or("missing option value")?
                .clone()
        };
        f.insert(k.clone(), v);
    }
    Ok(f)
}
fn required<'a>(f: &'a Flags, k: &str) -> ResultHD<&'a str> {
    Ok(f.get(k)
        .ok_or_else(|| format!("missing option {k}"))?
        .as_str())
}
pub fn manage(cmd: &str, args: &[String]) -> ResultHD<()> {
    if cmd != "storage" {
        let f = parse(args, &["--service", "--system", "--dry-run", "--bundle"])?;
        return install::run(
            cmd,
            f.get("--service").map_or("server", String::as_str),
            f.contains_key("--system") || install::system(),
            f.contains_key("--dry-run"),
            f.get("--bundle"),
        );
    }
    let (action, rest) = args
        .split_first()
        .ok_or("missing option inspect or migrate")?;
    let f = parse(
        rest,
        if action == "inspect" {
            &["--history"]
        } else {
            &["--history", "--from", "--topic"]
        },
    )?;
    let dest = Path::new(required(&f, "--history")?);
    if action == "inspect" {
        println!("{}", hd_journal::inspect(dest)?);
        return Ok(());
    }
    if action == "import-go" && !f.contains_key("--topic") {
        return legacy::native(Path::new(required(&f, "--from")?), dest);
    }
    if action != "migrate" {
        return Err("invalid storage action".into());
    }
    let topic = f.get("--topic").map_or("seat-observations", String::as_str);
    if !matches!(topic, "seat-observations" | "outbox" | "received") {
        return Err("invalid topic".into());
    }
    let source = Path::new(required(&f, "--from")?);
    let mut file = fs::File::open(source)?;
    file.try_lock()?;
    let ack = source.with_added_extension("ack");
    let marker = dest.with_added_extension("ack");
    if dest.try_exists()? || marker.try_exists()? {
        return Err("destination exists".into());
    }
    let parent = dest
        .parent()
        .filter(|p| !p.as_os_str().is_empty())
        .unwrap_or(Path::new("."));
    fs::create_dir_all(parent)?;
    let stage = dest.with_added_extension(format!("stage-{}", std::process::id()));
    fs::create_dir(&stage)?;
    let result = (|| -> ResultHD<Value> {
        let mut copy = fs::OpenOptions::new()
            .create_new(true)
            .write(true)
            .mode(0o600)
            .open(stage.join("journal.v1"))?;
        io::copy(&mut file, &mut copy)?;
        copy.sync_all()?;
        drop(copy);
        hd_journal::inspect(&stage)?;
        let log = hd_journal::Log::open(&stage, topic, |_, v| {
            if !v.is_object()
                || topic == "seat-observations" && (!v["ID"].is_string() || !v["State"].is_string())
            {
                return Err(io::Error::other("invalid telemetry record"));
            }
            Ok(())
        })?;
        let (base, next) = (log.base(), log.next());

        if topic == "outbox" {
            let offset = if ack.try_exists()? {
                fs::read_to_string(ack)?.parse::<u64>()?
            } else {
                0
            };
            if !(base..=next).contains(&offset) {
                return Err("outbox sequence mismatch".into());
            }
            log.reader().commit("wire", offset)?;
        }
        drop(log);
        fs::rename(&stage, dest)?;
        fs::File::open(parent)?.sync_all()?;
        Ok(json!({"engine":"dostoevsky-core","topic":topic,"base":base,"next":next,"path":dest}))
    })();
    if result.is_err() {
        let _ = fs::remove_dir_all(&stage);
    }
    println!("{}", result?);
    Ok(())
}
struct Client {
    http: reqwest::blocking::Client,
    base: String,
    token: Option<String>,
}
impl Client {
    fn new(f: &Flags) -> ResultHD<Self> {
        let port = f
            .get("--port")
            .map_or("8812", String::as_str)
            .parse::<u16>()
            .map_err(|_| "invalid port")?;
        if port == 0 {
            return Err("invalid port".into());
        }
        let mut b = reqwest::blocking::Client::builder()
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .connect_timeout(Duration::from_secs(3))
            .timeout(Duration::from_secs(27));
        let scheme = if let Some(ca) = f.get("--ca") {
            b = b.add_root_certificate(reqwest::Certificate::from_pem(&fs::read(ca)?)?);
            "https"
        } else {
            "http"
        };
        let token = if let Some(p) = f.get("--session-file") {
            let m = fs::symlink_metadata(p)?;
            if !m.is_file() || m.permissions().mode() & 0o077 != 0 || m.len() > 256 {
                return Err("invalid session file, require a private file".into());
            }
            let s = fs::read_to_string(p)?.trim().to_string();
            if s.len() != 64 || !s.bytes().all(|x| x.is_ascii_hexdigit()) {
                return Err("invalid session file".into());
            }
            Some(s)
        } else {
            None
        };
        Ok(Self {
            http: b.build()?,
            base: format!("{scheme}://127.0.0.1:{port}/api"),
            token,
        })
    }
    fn get(&self, path: &str) -> ResultHD<Value> {
        let mut q = self.http.get(format!("{}{path}", self.base));
        if let Some(t) = &self.token {
            q = q.header("Cookie", format!("hd_session={t}"))
        }
        let r = q.send().map_err(|_| "monitor unavailable")?;
        match r.status().as_u16() {
            200 => Ok(r.json()?),
            401 | 403 => Err("authentication required".into()),
            404 => Err("resource missing".into()),
            410 => Err("cursor expired".into()),
            409 => Err("cursor ahead".into()),
            503 if path.starts_with("/watch") => Err("retained read failed".into()),
            _ => Err("monitor unavailable".into()),
        }
    }
}
fn attention(v: &Value) -> bool {
    !matches!(
        v["State"].as_str(),
        Some("working" | "idle-ok" | "gone" | "unknown" | "offline" | "no-runner")
    )
}
pub fn read(cmd: &str, args: &[String]) -> ResultHD<()> {
    let mut allowed = vec!["--ca", "--session-file", "--port"];
    match cmd {
        "login" => allowed.push("--user"),
        "watch" => allowed.extend(["--cursor", "--once", "--id"]),
        "sessions" => allowed.extend(["--id", "--state", "--host", "--limit"]),
        "brief" => allowed.push("--limit"),
        "attention" => allowed.extend(["--host", "--limit"]),
        _ => {}
    }
    let mut f = parse(args, &allowed)?;
    if cmd == "login" || cmd == "logout" {
        use std::io::IsTerminal;
        let file = PathBuf::from(required(&f, "--session-file")?);
        let mut body = json!({});
        if cmd == "login" {
            f.remove("--session-file");
            if file.try_exists()? {
                return Err("destination exists, choose a new session file".into());
            }
            let user = required(&f, "--user")?;
            if io::stdin().is_terminal() {
                return Err("use a private pipe for password input".into());
            }
            let mut secret = String::new();
            io::stdin().take(260).read_to_string(&mut secret)?;
            if secret.len() > 258 {
                return Err("invalid password length".into());
            }
            body = json!({"user":user,"password":secret.trim_end_matches(['\r','\n'])});
        }
        let c = Client::new(&f)?;
        let mut q = c
            .http
            .post(format!("{}/owner/{cmd}", c.base))
            .header("X-HD-Action", "1")
            .json(&body);
        if let Some(t) = &c.token {
            q = q.header("Cookie", format!("hd_session={t}"))
        }
        let response = q.send().map_err(|_| "monitor unavailable")?;
        match response.status().as_u16() {
            204 => {}
            401 | 403 => return Err("authentication required".into()),
            429 => return Err("rate limited".into()),
            _ => return Err("owner request failed".into()),
        }
        if cmd == "login" {
            let token = response
                .headers()
                .get("set-cookie")
                .and_then(|h| h.to_str().ok())
                .and_then(|v| v.split(';').next())
                .and_then(|v| v.strip_prefix("hd_session="))
                .filter(|s| s.len() == 64 && s.bytes().all(|b| b.is_ascii_hexdigit()))
                .ok_or("invalid session response")?;
            let mut out = fs::OpenOptions::new()
                .create_new(true)
                .write(true)
                .mode(0o600)
                .open(&file)?;
            out.write_all(token.as_bytes())?;
            out.sync_all()?;
        } else if fs::read_to_string(&file)?.trim() == c.token.as_deref().unwrap_or("") {
            fs::remove_file(&file)?
        }
        println!("{}", json!({"authenticated":cmd=="login","file":file}));
        return Ok(());
    }
    let client = Client::new(&f)?;
    let id = f.get("--id");
    if id.is_some_and(|s| {
        s.is_empty()
            || !s
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b"._-:".contains(&b))
    }) {
        return Err("invalid ID".into());
    }
    if cmd == "doctor" {
        let paths = env::var_os("PATH").unwrap_or_default();
        let tools=["tmux","ps","git"].map(|name|json!({"name":name,"available":env::split_paths(&paths).any(|p|p.join(name).metadata().is_ok_and(|m|m.is_file()&&m.mode()&0o111!=0))}));
        let result = client.get("/health");
        let up = result.is_ok();
        let error = result.as_ref().err().map(|e| e.to_string());
        println!(
            "{}",
            json!({"version":env!("CARGO_PKG_VERSION"),"database":"dostoevsky-core","tools":tools,"reachable":up,"health":result.ok(),"error":error,"next":if up{"harnessdoctor attention"}else if error.as_deref()==Some("authentication required"){"Supply --session-file"}else{"harnessdoctor server"}})
        );
        return Ok(());
    }
    if cmd == "brief" {
        let v = client.get("/snapshot")?;
        let rows = v["sessions"].as_array().ok_or("invalid snapshot")?;
        let limit = f
            .get("--limit")
            .map_or("10", String::as_str)
            .parse::<usize>()
            .map_err(|_| "invalid limit")?;
        let mut counts = BTreeMap::new();
        let mut alerts = vec![];
        for row in rows {
            *counts
                .entry(row["State"].as_str().unwrap_or("unknown"))
                .or_insert(0usize) += 1;
            if attention(row) {
                alerts.push(json!({"id":row["ID"],"host":row["Host"],"state":row["State"],"rule":row["Rule"],"since":row["Since"],"next":["harnessdoctor","sessions","--id",row["ID"]]}));
            }
        }
        let total = alerts.len();
        alerts.truncate(limit);
        let next = if let Some(c) = v["cursor"].as_u64() {
            json!([
                "harnessdoctor",
                "watch",
                "--cursor",
                c.to_string(),
                "--once"
            ])
        } else {
            Value::Null
        };
        let repos = if v["demo"] == true {
            client.get("/repositories")?["Repos"]
                .as_array()
                .map(Vec::len)
        } else {
            v["repositories"].as_array().map(Vec::len)
        };
        println!(
            "{}",
            json!({"schema":1,"at":v["at"],"cursor":v["cursor"],"demo":v["demo"],"sessions":rows.len(),"states":counts,"repositories":repos,"scanning":v["scanning"],"attentionCount":total,"attention":alerts,"warnings":v["warnings"],"next":next})
        );
        return Ok(());
    }
    if cmd == "watch" {
        let mut cursor = f
            .get("--cursor")
            .map(|s| s.parse::<u64>())
            .transpose()
            .map_err(|_| "invalid cursor")?;
        loop {
            let (kind, mut page) = match cursor {
                None => ("snapshot", client.get("/sessions")?),
                Some(n) => ("delta", client.get(&format!("/watch?cursor={n}"))?),
            };
            cursor = Some(page["cursor"].as_u64().ok_or("invalid server cursor")?);
            page["type"] = json!(kind);
            let rows = if kind == "snapshot" {
                "sessions"
            } else {
                "changes"
            };
            if let Some(id) = id {
                page[rows]
                    .as_array_mut()
                    .ok_or("invalid page")?
                    .retain(|s| s["ID"] == *id)
            }
            writeln!(io::stdout().lock(), "{page}")?;
            if f.contains_key("--once") {
                return Ok(());
            }
        }
    }
    let mut v = match cmd {
        "github" => client.get("/github")?,
        "health" => client.get("/health")?,
        "repositories" => client.get("/repositories")?,
        _ => {
            if let Some(id) = id {
                if f.keys()
                    .any(|k| matches!(k.as_str(), "--state" | "--host" | "--limit"))
                {
                    return Err("invalid option combination".into());
                }
                client.get(&format!("/sessions/{id}"))?
            } else {
                client.get("/sessions")?
            }
        }
    };
    if let Some(rows) = v["sessions"].as_array_mut() {
        rows.retain(|s| {
            (cmd != "attention" || attention(s))
                && f.get("--host").is_none_or(|h| s["Host"] == *h)
                && f.get("--state").is_none_or(|h| s["State"] == *h)
        });
        if let Some(n) = f.get("--limit") {
            rows.truncate(n.parse().map_err(|_| "invalid limit")?)
        }
    }
    println!("{v}");
    Ok(())
}
