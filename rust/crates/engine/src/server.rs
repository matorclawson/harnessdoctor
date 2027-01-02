use super::*;
use axum::{
    body::Bytes,
    extract::{DefaultBodyLimit, State},
    http::{header, HeaderMap, StatusCode, Uri},
    response::{
        sse::{Event, KeepAlive},
        Html, IntoResponse, Redirect, Response, Sse,
    },
    routing::{get, post},
    Json, Router,
};
use history::Shared;
use percent_encoding::percent_decode_str;
use std::{collections::HashMap, convert::Infallible, net::TcpListener};
include!(concat!(env!("OUT_DIR"), "/assets.rs"));
#[derive(Clone)]
struct App {
    feed: Shared,
    owner: Arc<Mutex<auth::Owner>>,
    fleet: Option<Arc<relay::Fleet>>,
    port: u16,
    tls: bool,
    host: Option<String>,
    oidc: Option<Arc<oidc::Provider>>,
}
const VERSION: &str = env!("CARGO_PKG_VERSION");
fn failure(n: u16) -> Response {
    StatusCode::from_u16(n).unwrap().into_response()
}
fn allowed(app: &App, headers: &HeaderMap) -> bool {
    let host = headers
        .get("host")
        .and_then(|h| h.to_str().ok())
        .unwrap_or("");
    match &app.host {
        Some(expected) => host.eq_ignore_ascii_case(expected),
        None => [
            format!("localhost:{}", app.port),
            format!("127.0.0.1:{}", app.port),
        ]
        .contains(&host.to_string()),
    }
}
async fn pair(State(app): State<App>, uri: Uri, h: HeaderMap, Json(body): Json<Value>) -> Response {
    if !allowed(&app, &h)
        || h.get("sec-fetch-site").is_some_and(|v| v == "cross-site")
        || uri.path().starts_with("/api/owner/") && !h.get("x-hd-action").is_some_and(|v| v == "1")
    {
        return failure(403);
    }
    let action = uri.path().rsplit('/').next().unwrap().to_owned();
    let token = auth::Owner::token(&h);
    let Some(f) = app.fleet.clone() else {
        return failure(404);
    };
    match tokio::task::spawn_blocking(move || {
        f.handshake(&action, &body, &app.owner.lock().unwrap(), &token)
    })
    .await
    {
        Ok(Ok(v)) => Json(v).into_response(),
        Ok(Err(n)) => failure(n),
        Err(_) => failure(503),
    }
}
async fn change(
    axum::extract::ConnectInfo(remote): axum::extract::ConnectInfo<std::net::SocketAddr>,
    State(app): State<App>,
    uri: Uri,
    h: HeaderMap,
    Json(body): Json<Value>,
) -> Response {
    if !allowed(&app, &h) || !h.get("x-hd-action").is_some_and(|v| v == "1") {
        return failure(403);
    }
    if h.get("sec-fetch-site").is_some_and(|v| v == "cross-site") {
        return failure(403);
    }
    let token = auth::Owner::token(&h);
    let action = uri.path().rsplit('/').next().unwrap().to_string();
    if action == "verify-update" {
        {
            let a = app.owner.lock().unwrap();
            if !a.enabled() || !a.allows(&token) {
                return failure(403);
            }
        }
        return match tokio::task::spawn_blocking(|| {
            install::Layout::new("server", install::system())
                .ok()
                .and_then(|l| release::verify(&l.state.join("candidate")).ok())
        })
        .await
        {
            Ok(Some(v)) => Json(v).into_response(),
            _ => (
                StatusCode::CONFLICT,
                "No trusted signed candidate is available. Activation is blocked.",
            )
                .into_response(),
        };
    }
    if app.oidc.is_some() && matches!(action.as_str(), "login" | "password" | "setup") {
        return failure(403);
    }
    if action == "revoke" || action == "activity" {
        let a = app.owner.lock().unwrap();
        if !a.enabled() || !a.allows(&token) {
            return failure(403);
        }
        let Some(f) = &app.fleet else {
            return failure(404);
        };
        if action == "activity" {
            let Some(on) = body["on"].as_bool() else {
                return failure(400);
            };
            f.toggle_activity(on);
            return StatusCode::NO_CONTENT.into_response();
        }
        return match f.revoke(body["id"].as_str().unwrap_or("")) {
            Ok(()) => StatusCode::NO_CONTENT.into_response(),
            Err(n) => failure(n),
        };
    }
    let Ok(result) = tokio::task::spawn_blocking(move || {
        app.owner
            .lock()
            .unwrap()
            .change(remote.ip(), &action, &token, &body)
    })
    .await
    else {
        return failure(500);
    };
    match result {
        Ok(key) => {
            let age = if key.is_empty() { 0 } else { 43200 };
            let secure = if app.tls { "; Secure" } else { "" };
            (
                [(
                    header::SET_COOKIE,
                    format!(
                        "hd_session={key}; Path=/; Max-Age={age}; HttpOnly; SameSite=Strict{secure}"
                    ),
                )],
                StatusCode::NO_CONTENT,
            )
                .into_response()
        }
        Err(401) => (StatusCode::UNAUTHORIZED, "Invalid or expired credentials").into_response(),
        Err(n) => failure(n),
    }
}
fn release_hash() -> &'static str {
    use sha2::{Digest, Sha256};
    static HASH: std::sync::OnceLock<String> = std::sync::OnceLock::new();
    HASH.get_or_init(|| {
        let Ok(mut f) = env::current_exe().and_then(fs::File::open) else {
            return String::new();
        };
        let mut hash = Sha256::new();
        if io::copy(&mut f, &mut hash).is_err() {
            return String::new();
        }
        format!("sha256:{:x}", hash.finalize())
    })
}
// Never acquire owner or peer locks with the board held. Projection takes peers before board.
fn access_summary(app: &App) -> (usize, bool) {
    let n = app
        .fleet
        .as_ref()
        .map(|f| {
            f.info()
                .iter()
                .filter(|d| d["reader"] != true && d["revoked"] != true)
                .count()
        })
        .unwrap_or(0);
    let owner = app.owner.lock().unwrap().enabled();
    (n, owner)
}
fn health(app: &App, b: &history::Board, access: (usize, bool)) -> Value {
    let mut warnings = b.snapshot["warnings"]
        .as_array()
        .cloned()
        .unwrap_or_default();
    let age = now() - b.snapshot["at"].as_i64().unwrap_or(now());
    if age > 15.max(3 * b.snapshot["intervalMs"].as_i64().unwrap_or(1000) / 1000) {
        warnings.push(json!("Sampling delayed. Last observation may be stale."))
    }
    let (n, owner) = access;
    json!({"discontinuities":b.gaps.load(std::sync::atomic::Ordering::Relaxed),"restoredCursor":b.restored,"database":if b.snapshot["demo"]==true{"memory"}else{"dostoevsky-core"},"release":release_hash(),"demo":b.snapshot["demo"],"version":VERSION,"at":b.snapshot["at"],"cursor":b.cursor,"sampleMs":b.snapshot["sampleMs"],"warnings":warnings,"recovery":warnings.iter().filter_map(Value::as_str).collect::<Vec<_>>().join(" · "),"activityAvailable":app.fleet.is_some()&&owner,"split":owner||app.fleet.is_some(),"collectors":n})
}
fn escaped(s: &str) -> String {
    s.replace('&', "&amp;")
        .replace('<', "&lt;")
        .replace('>', "&gt;")
        .replace('"', "&quot;")
}
fn page(app: &App, path: &str, public: bool, q: &HashMap<String, String>) -> Response {
    let access = access_summary(app);
    let b = app.feed.state.lock().unwrap();
    let mut data = if public {
        json!({"route":&path[1..],"oidc":app.oidc.is_some()})
    } else {
        json!({"sessions":b.snapshot["sessions"],"cursor":b.rows_cursor(),"health":health(app,&b,access),"detail":null,"repos":b.repos,"tree":"","repo":""})
    };
    let (route, title) = match path {
        "/sessions" => ("".into(), "Sessions".into()),
        "/attention" => ("attention".into(), "Needs attention".into()),
        "/repositories" => ("repositories".into(), "Repositories".into()),
        "/devices" | "/collectors" | "/devices/add" | "/connect" => {
            ("devices".into(), "Devices".into())
        }
        "/account" | "/account/password" => {
            return Redirect::temporary("/settings/security").into_response();
        }
        "/settings" | "/settings/about" | "/settings/security" | "/settings/general"
        | "/settings/updates" => ("settings".into(), "Settings".into()),
        "/start" => ("start".into(), "Get started".into()),
        "/login/reset" => ("login/reset".into(), "Account recovery".into()),
        "/login" => ("login".into(), "Sign in".into()),
        "/setup" => ("setup".into(), "Set up".into()),
        p if p.starts_with("/sessions/") => {
            let id = &p[10..];
            let Some(detail) = b.details.get(id) else {
                return failure(404);
            };
            data["detail"] = detail.clone();
            (format!("session/{id}"), id.to_owned())
        }
        p if p.starts_with("/repositories/") => {
            let r = &p[14..];
            let (rid, tid) = r.split_once("/worktrees/").unwrap_or((r, ""));
            let Some(repo) = b.repos["Repos"]
                .as_array()
                .into_iter()
                .flatten()
                .find(|v| v["ID"] == rid)
            else {
                return failure(404);
            };
            data["repo"] = json!(rid);
            if tid.is_empty() {
                (
                    format!("repository/{rid}"),
                    repo["Name"].as_str().unwrap_or(rid).to_owned(),
                )
            } else {
                let Some(tree) = repo["Trees"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .find(|t| t["ID"] == tid)
                else {
                    return failure(404);
                };
                data["tree"] = json!(tid);
                (
                    "worktree".to_string(),
                    tree["Branch"].as_str().unwrap_or(tid).to_owned(),
                )
            }
        }
        _ => return failure(404),
    };
    data["route"] = json!(route);
    data["title"] = json!(title);
    drop(b);
    let query = q.get("q").cloned().unwrap_or_default().to_lowercase();
    let status = q.get("status").map(String::as_str).unwrap_or("all");
    let mut summary = format!(
        r#"<div class="shell"><header class="mobilehead"><a class="brand" href="/sessions">Harnessdoctor</a></header><aside><a class="brand" href="/sessions">Harnessdoctor</a><small class="sectionlabel">MODULES</small><nav><a class="navlink" href="/sessions">Sessions</a><a class="navlink" href="/attention">Needs attention</a><a class="navlink" href="/repositories">Repositories</a><a class="navlink" href="/settings">Settings</a></nav></aside><main><header class="top">Harnessdoctor · Snapshot</header><div class="content"><h1>{}</h1>"#,
        escaped(&title)
    );
    if matches!(path, "/sessions" | "/attention") {
        summary.push_str(&format!(r#"<form method="get"><label>Search sessions <input name="q" type="search" value="{}"></label><button>Search</button></form><nav class="tabs"><a href="/sessions">All sessions</a> · <a href="/attention">Needs attention</a> · <a href="?status=working">Working</a> · <a href="?status=idle-ok">Idle</a></nav>"#,escaped(&query)));
    }
    summary.push_str("<section class='panel setting'><ul>");
    if public {
        summary.push_str("<li>Enable JavaScript to sign in.</li>")
    } else if path.starts_with("/repositories") {
        for r in data["repos"]["Repos"]
            .as_array()
            .into_iter()
            .flatten()
            .filter(|r| path == "/repositories" || r["ID"] == data["repo"])
        {
            summary.push_str(&format!(
                "<li><a href='/repositories/{}'>{}</a><ul>",
                escaped(r["ID"].as_str().unwrap_or("")),
                escaped(r["Name"].as_str().unwrap_or(""))
            ));
            for t in r["Trees"]
                .as_array()
                .into_iter()
                .flatten()
                .filter(|t| data["tree"] == "" || t["ID"] == data["tree"])
            {
                summary.push_str(&format!(
                    "<li><a href='/repositories/{}/worktrees/{}'>{}</a> · {}</li>",
                    escaped(r["ID"].as_str().unwrap_or("")),
                    escaped(t["ID"].as_str().unwrap_or("")),
                    escaped(t["Branch"].as_str().unwrap_or("")),
                    escaped(t["Commit"]["SHA"].as_str().unwrap_or(""))
                ))
            }
            summary.push_str("</ul></li>");
        }
    } else {
        for s in data["sessions"]
            .as_array()
            .into_iter()
            .flatten()
            .filter(|s| data["detail"].is_null() || s["ID"] == data["detail"]["Session"]["ID"])
        {
            let state = s["State"].as_str().unwrap_or("");
            let needs = !matches!(
                state,
                "idle-ok" | "working" | "offline" | "no-runner" | "gone" | "unknown"
            );
            if data["detail"].is_null()
                && ((path == "/attention" || status == "attention") && !needs
                    || !matches!(status, "all" | "attention") && status != state
                    || !["ID", "Name", "CLI", "Host", "State"]
                        .iter()
                        .any(|k| s[*k].as_str().unwrap_or("").to_lowercase().contains(&query)))
            {
                continue;
            }
            let id = escaped(s["ID"].as_str().unwrap_or(""));
            summary.push_str(&format!(
                "<li><a href='/sessions/{id}'>{id}</a> · {} · {}</li>",
                escaped(s["State"].as_str().unwrap_or("")),
                escaped(s["Rule"].as_str().unwrap_or(""))
            ));
        }
    }
    summary.push_str("</ul></section>");
    if let Some(items) = data["detail"]["History"].as_array() {
        summary.push_str("<section class='panel setting'><h2>Status history</h2>");
        for h in items {
            summary.push_str(&format!(
                "<p>{} · {} · {}</p>",
                h["At"].as_i64().unwrap_or_default(),
                escaped(h["State"].as_str().unwrap_or("")),
                escaped(h["Rule"].as_str().unwrap_or(""))
            ))
        }
        summary.push_str("</section>");
    }
    summary.push_str("</div></main></div>");
    let payload = data
        .to_string()
        .replace('<', "\\u003c")
        .replace('>', "\\u003e")
        .replace('&', "\\u0026");
    let shell = std::str::from_utf8(asset("/sessions/index.html").unwrap().1).unwrap();
    let mut shell = shell.to_owned();
    if let (Some(a), Some(z)) = (shell.find("<title>"), shell.find("</title>")) {
        if z > a {
            shell.replace_range(a + 7..z, &format!("{} · Harnessdoctor", escaped(&title)));
        }
    }
    let html = shell.replace("<!--HD_DOCUMENT-->", &summary).replace(
        "</head>",
        &format!("<script id=\"hd-data\" type=\"application/json\">{payload}</script></head>"),
    );
    Html(html).into_response()
}
async fn read(
    State(app): State<App>,
    uri: Uri,
    h: HeaderMap,
    axum::extract::Query(q): axum::extract::Query<HashMap<String, String>>,
) -> Response {
    if !allowed(&app, &h) {
        return failure(403);
    }
    let Ok(decoded) = percent_decode_str(uri.path()).decode_utf8() else {
        return failure(400);
    };
    let path = decoded.trim_end_matches('/');
    if path == "/login/reset" {
        if let Some(o) = &app.oidc {
            return Redirect::temporary(o.reset()).into_response();
        }
        return page(&app, path, true, &q);
    }
    if path == "/login/openpassword" {
        let Some(o) = &app.oidc else {
            return failure(404);
        };
        let Some((url, state)) = o.start() else {
            return failure(429);
        };
        return (
            [(
                header::SET_COOKIE,
                format!(
                    "__Host-hd_flow={state}; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=300"
                ),
            )],
            Redirect::temporary(&url),
        )
            .into_response();
    }
    if path == "/login/callback" {
        let Some(o) = &app.oidc else {
            return failure(404);
        };
        let (Some(state), Some(code)) = (q.get("state"), q.get("code")) else {
            return failure(400);
        };
        let cookie = h.get("cookie").and_then(|v| v.to_str().ok()).and_then(|v| {
            v.split(';')
                .find_map(|s| s.trim().strip_prefix("__Host-hd_flow="))
        });
        if cookie != Some(state.as_str()) {
            return failure(401);
        }
        let Some(expiry) = o.finish(state, code).await else {
            return failure(401);
        };
        let age = (expiry - now()).clamp(0, 300);
        if age == 0 {
            return failure(401);
        }
        let Ok(key) = app.owner.lock().unwrap().issue(expiry) else {
            return failure(403);
        };
        return (
            [(
                header::SET_COOKIE,
                format!(
                    "hd_session={key}; Path=/; Secure; HttpOnly; SameSite=Strict; Max-Age={age}"
                ),
            )],
            Redirect::temporary("/sessions"),
        )
            .into_response();
    }
    if let Some((kind, bytes)) = asset(path) {
        if !path.ends_with(".html") {
            return ([(header::CONTENT_TYPE, kind)], bytes).into_response();
        }
    }
    let token = auth::Owner::token(&h);
    let (allowed, setup) = {
        let a = app.owner.lock().unwrap();
        (a.allows(&token), a.setup())
    };
    if !allowed {
        let login = if setup { "/setup" } else { "/login" };
        if path.starts_with("/api/") {
            return failure(401);
        }
        if path == login {
            return page(&app, path, true, &q);
        }
        return Redirect::temporary(&format!(
            "{login}?next={}",
            percent_encoding::utf8_percent_encode(
                &uri.to_string(),
                percent_encoding::NON_ALPHANUMERIC
            )
        ))
        .into_response();
    }
    if matches!(path, "" | "/login" | "/setup" | "/index.html") {
        return Redirect::temporary("/sessions").into_response();
    }
    if !path.starts_with("/api/") {
        return page(&app, path, false, &q);
    }
    let mut rx = app.feed.tx.subscribe();
    if path == "/api/stream" {
        let Some(start) = h
            .get("last-event-id")
            .and_then(|v| v.to_str().ok())
            .or_else(|| q.get("cursor").map(String::as_str))
            .unwrap_or("0")
            .parse::<u64>()
            .ok()
        else {
            return failure(400);
        };
        let events = futures_util::stream::unfold(
            (app, rx, start, token, false),
            |(app, mut rx, cursor, key, done)| async move {
                if done {
                    return None;
                }
                loop {
                    if !app.owner.lock().unwrap().allows(&key) {
                        return None;
                    }
                    let data = app.feed.state.lock().unwrap().page(cursor);
                    let (ev, next, end) = match data {
                        Err(error) => (
                            Event::default()
                                .event("discontinuity")
                                .data(error.to_string()),
                            cursor,
                            true,
                        ),
                        Ok(v) if v["cursor"] != cursor => {
                            let n = v["cursor"].as_u64().unwrap();
                            (
                                Event::default().id(n.to_string()).data(v.to_string()),
                                n,
                                false,
                            )
                        }
                        _ => {
                            match tokio::time::timeout(Duration::from_secs(10), rx.changed()).await
                            {
                                Ok(Ok(())) => continue,
                                Ok(Err(_)) => return None,
                                Err(_) => (Event::default().comment("live"), cursor, false),
                            }
                        }
                    };
                    return Some((Ok::<_, Infallible>(ev), (app, rx, next, key, end)));
                }
            },
        );
        return Sse::new(events)
            .keep_alive(KeepAlive::default())
            .into_response();
    }
    let watch = path == "/api/watch";
    if watch || path == "/api/repositories" && q.contains_key("after") {
        let Some(cursor) = q
            .get(if watch { "cursor" } else { "after" })
            .and_then(|s| s.parse::<u64>().ok())
        else {
            return failure(400);
        };
        let _ = tokio::time::timeout(Duration::from_secs(20), async {
            loop {
                let same = {
                    let b = app.feed.state.lock().unwrap();
                    if watch {
                        b.cursor == cursor
                    } else {
                        b.repos["Version"] == cursor
                    }
                };
                if !same || rx.changed().await.is_err() {
                    break;
                }
            }
        })
        .await;
        if !app.owner.lock().unwrap().allows(&token) {
            return failure(401);
        }
        if watch {
            return match app.feed.state.lock().unwrap().page(cursor) {
                Ok(v) => Json(v).into_response(),
                Err(error) => (
                    match error["code"].as_str() {
                        Some("cursor_expired") => StatusCode::GONE,
                        Some("cursor_ahead") => StatusCode::CONFLICT,
                        _ => StatusCode::SERVICE_UNAVAILABLE,
                    },
                    Json(error),
                )
                    .into_response(),
            };
        }
    }
    if path == "/api/activity" {
        if !app.owner.lock().unwrap().enabled() {
            return failure(403);
        }
        let Some(f) = &app.fleet else {
            return failure(404);
        };
        return Json(f.activity()).into_response();
    }
    if path == "/api/health" {
        let access = access_summary(&app);
        let b = app.feed.state.lock().unwrap();
        return Json(health(&app, &b, access)).into_response();
    }
    let b = app.feed.state.lock().unwrap();
    let v = match path {
        "/api/snapshot" => b.snapshot.clone(),
        "/api/sessions" => {
            json!({"sessions":b.snapshot["sessions"],"cursor":b.rows_cursor(),"warnings":b.snapshot["warnings"]})
        }
        "/api/seats" => json!({"seats":b.snapshot["sessions"],"cursor":b.rows_cursor()}),
        "/api/repositories" => b.repos.clone(),
        "/api/github" => json!(b.github.values().collect::<Vec<_>>()),
        "/api/version" => json!({"version":VERSION}),
        "/api/discovery" => discovery(),
        "/api/owner" => {
            let scanning = b.snapshot["scanning"].clone();
            drop(b);
            let mut info = app.owner.lock().unwrap().info();
            info["pairing"] = json!(app.fleet.is_some() && info["owner"] == true);
            info["devices"] = json!(app.fleet.as_ref().map(|f| f.info()).unwrap_or_default());
            info["oidc"] = json!(app.oidc.is_some());
            info["scanning"] = scanning;
            info
        }
        p if p.starts_with("/api/sessions/") || p.starts_with("/api/seats/") => {
            let Some(d) = b.details.get(p.rsplit('/').next().unwrap()) else {
                return failure(404);
            };
            if p.starts_with("/api/seats/") {
                json!({"Seat":d["Session"],"History":d["History"],"Points":d["Points"]})
            } else {
                d.clone()
            }
        }
        _ => return failure(404),
    };
    Json(v).into_response()
}
pub async fn ingest(
    State(f): State<Arc<relay::Fleet>>,
    uri: Uri,
    h: HeaderMap,
    body: Bytes,
) -> Response {
    match tokio::task::spawn_blocking(move || f.ingest(uri.path(), h, &body)).await {
        Ok(Ok(v)) => Json(v).into_response(),
        Ok(Err(n)) => failure(n),
        _ => failure(500),
    }
}
pub fn start(
    port: u16,
    feed: Shared,
    mut owner: auth::Owner,
    fleet: Option<Arc<relay::Fleet>>,
    tls: Option<(String, String)>,
    bind: Option<String>,
    host: Option<String>,
    provider: Option<String>,
) -> ResultHD<()> {
    let ip = bind
        .as_deref()
        .unwrap_or("127.0.0.1")
        .parse::<std::net::IpAddr>()?;
    if let Some(ref h) = host {
        if h.is_empty() || h.contains('@') || h.parse::<axum::http::uri::Authority>().is_err() {
            return Err("invalid allowed authority".into());
        }
    }
    if !ip.is_loopback() || provider.is_some() || host.is_some() {
        if !owner.enabled() || owner.setup() || tls.is_none() || host.is_none() {
            return Err(
                "use a configured owner, TLS and --allow-host for a named or remote service".into(),
            );
        }
    }
    if !ip.is_loopback() && provider.is_none() {
        return Err("remote access requires OpenPassword".into());
    }
    let oidc = provider
        .map(|p| oidc::Provider::load(&p, host.as_deref().unwrap_or("")).map(Arc::new))
        .transpose()?;
    let listener = TcpListener::bind((ip, port))?;
    owner.bind_identity(oidc.as_ref().map_or(Value::Null, |p| p.binding()))?;
    listener.set_nonblocking(true)?;
    let app = App {
        feed,
        owner: Arc::new(Mutex::new(owner)),
        fleet: fleet.clone(),
        port,
        tls: tls.is_some(),
        host: host.clone(),
        oidc,
    };
    let mut routes = Router::new()
        .route("/api/handshake/start", post(pair))
        .route("/api/handshake/finish", post(pair))
        .route("/api/owner/pair-review", post(pair))
        .route("/api/owner/pair-approve", post(pair))
        .route("/api/owner/{action}", post(change))
        .fallback(get(read))
        .with_state(app);
    let mut extra = None;
    if let Some(f) = fleet {
        let r = Router::new()
            .route("/api/collector/activity", post(ingest))
            .route("/api/collector/batch", post(ingest))
            .route("/api/collector/status", post(ingest))
            .route("/api/reader/board", post(ingest))
            .with_state(f.clone());
        if f.port != port && tls.is_none() {
            let l = TcpListener::bind(("127.0.0.1", f.port))?;
            l.set_nonblocking(true)?;
            extra = Some((l, r.clone()));
        }
        routes = routes.merge(r);
    }
    let routes=routes.layer(DefaultBodyLimit::max(2<<20)).layer(axum::middleware::map_response(|mut r:Response|async move{
 let h=r.headers_mut();h.insert("cache-control","no-store".parse().unwrap());h.insert("x-content-type-options","nosniff".parse().unwrap());h.insert("referrer-policy","no-referrer".parse().unwrap());h.insert("cross-origin-resource-policy","same-origin".parse().unwrap());
 h.insert("content-security-policy","default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'".parse().unwrap());r}));
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .worker_threads(3)
        .enable_all()
        .build()?;
    let cert = if let Some((cert, key)) = tls {
        #[allow(deprecated)]
        let _ = rustls::crypto::ring::default_provider().install_default();
        Some(
            runtime.block_on(axum_server::tls_rustls::RustlsConfig::from_pem_file(
                cert, key,
            ))?,
        )
    } else {
        None
    };
    eprintln!(
        "{}://{}/sessions",
        if cert.is_some() { "https" } else { "http" },
        host.unwrap_or_else(|| std::net::SocketAddr::new(ip, port).to_string())
    );
    thread::spawn(move || {
        runtime.block_on(async move {
            if let Some((l, r)) = extra {
                tokio::spawn(async move {
                    axum::serve(tokio::net::TcpListener::from_std(l).unwrap(), r)
                        .await
                        .unwrap()
                });
            }
            let result = if let Some(cert) = cert {
                axum_server::from_tcp_rustls(listener, cert)
                    .unwrap()
                    .serve(routes.into_make_service_with_connect_info::<std::net::SocketAddr>())
                    .await
            } else {
                axum::serve(
                    tokio::net::TcpListener::from_std(listener).unwrap(),
                    routes.into_make_service_with_connect_info::<std::net::SocketAddr>(),
                )
                .await
            };
            if let Err(e) = result {
                eprintln!("HTTP listener failed: {e}");
                std::process::exit(1)
            }
        })
    });
    Ok(())
}
