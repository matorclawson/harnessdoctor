use super::*;
use ed25519_dalek::{Signature, Signer, SigningKey, VerifyingKey};
use std::collections::BTreeMap;
use std::os::unix::fs::PermissionsExt;
fn hex(bytes: &[u8]) -> String {
    bytes.iter().map(|b| format!("{b:02x}")).collect()
}
fn decode(s: &str) -> ResultHD<[u8; 32]> {
    if s.len() != 64 || !s.is_ascii() {
        return Err("invalid public key".into());
    }
    let mut bytes = [0; 32];
    for (i, b) in bytes.iter_mut().enumerate() {
        *b = u8::from_str_radix(&s[i * 2..i * 2 + 2], 16)?;
    }
    Ok(bytes)
}
pub fn keygen(path: &Path) -> ResultHD<()> {
    let _guard = lock(path)?;
    if path.try_exists()? {
        return Err("key already exists".into());
    }
    let mut seed = [0; 32];
    fs::File::open("/dev/urandom")?.read_exact(&mut seed)?;
    atomic(path, &seed)?;
    println!(
        "{}",
        hex(SigningKey::from_bytes(&seed).verifying_key().as_bytes())
    );
    Ok(())
}
fn key(cfg: &Value) -> ResultHD<SigningKey> {
    let path = Path::new(cfg["keyFile"].as_str().ok_or("missing keyFile")?);
    let m = fs::symlink_metadata(path)?;
    if !m.is_file() || m.permissions().mode() & 0o077 != 0 || m.len() != 32 {
        return Err("expected private 32-byte key with mode 0600".into());
    }
    let mut bytes = [0; 32];
    fs::File::open(path)?.read_exact(&mut bytes)?;
    Ok(SigningKey::from_bytes(&bytes))
}
fn port(cfg: &Value) -> ResultHD<u16> {
    let p = cfg["port"].as_u64().ok_or("missing relay port")?;
    if !(1..=65535).contains(&p) {
        return Err("invalid relay port".into());
    }
    Ok(p as u16)
}
use axum::http::HeaderMap;
use base64::{engine::general_purpose::STANDARD, Engine};
use hd_journal::Log;
use sha2::{Digest, Sha256};
use std::collections::VecDeque;
fn message(id: &str, path: &str, stamp: &str, nonce: &str, body: &[u8]) -> String {
    format!(
        "harnessdoctor/1\n{id}\nPOST\n{path}\n{stamp}\n{nonce}\n{:x}",
        Sha256::digest(body)
    )
}
fn ack(sig: &str, next: u64) -> String {
    format!("HD-ACK-2\n{sig}\n{next}")
}
fn permitted(mut event: Value, scan: bool, paths: bool) -> Value {
    if !scan && event.get("Inventory").is_some() {
        return json!({"Inventory":[]});
    }
    if !scan || !paths {
        if let Some(row) = event.get_mut("Session") {
            for k in ["Checkout", "Worktree", "Repository"] {
                if row[k]
                    .as_str()
                    .is_some_and(|p| p.contains('/') || p.contains(char::from(92)))
                {
                    row[k] = json!("")
                }
            }
        }
        if let Some(inv) = event.get_mut("Inventory") {
            let mut b = json!({"repositories":inv});
            if inv.as_array().is_some_and(|a| {
                a.iter()
                    .any(|r| r["path"].as_str().is_some_and(|p| p.contains('/')))
            }) {
                repo::privacy(&mut b, false);
                *inv = b["repositories"].take()
            }
        }
    }
    event
}
fn charge(v: &Value) -> u64 {
    // Match the conservative journal reservation, including encoding overhead.
    (v.to_string().len() as u64) * 2 + 512 + v["ID"].as_str().unwrap_or("event").len() as u64 * 6
}
struct Queue {
    reserved: u64,
    consent: Option<(bool, bool)>,
    first: u64,
    items: VecDeque<Value>,
}
#[path = "activity.rs"]
mod activity;
pub struct Sender {
    limit: u64,
    worker: activity::Worker,
    activity_endpoint: (reqwest::blocking::Client, String),
    log: Log,
    queue: Arc<(Mutex<Queue>, Condvar)>,
    sent: BTreeMap<String, Value>,
    repos: Value,
    last: i64,
}
impl Sender {
    pub fn start(c: &Value, limit: u64) -> ResultHD<Self> {
        let sk = key(c)?;
        let server =
            VerifyingKey::from_bytes(&decode(c["serverKey"].as_str().ok_or("serverKey")?)?)
                .map_err(|_| "invalid public key")?;
        let id = c["id"]
            .as_str()
            .map(str::to_string)
            .unwrap_or_else(|| hex(sk.verifying_key().as_bytes()));
        let path = PathBuf::from(c["outbox"].as_str().ok_or("outbox")?);
        if path.is_file() || path.with_added_extension("migration").exists() {
            return Err("legacy collector state requires migration".into());
        }
        let marker = path.with_added_extension("ack");
        let legacy = if marker.try_exists()? {
            fs::read_to_string(&marker)?.parse()?
        } else {
            0
        };
        let mut q = Queue {
            reserved: 0,
            consent: None,
            first: 0,
            items: VecDeque::new(),
        };
        let mut sent = BTreeMap::new();
        let mut repos = Value::Null;
        let log = Log::open(&path, "outbox", |i, v| {
            if let Some(s) = v.get("Session") {
                let id = s["ID"].as_str().unwrap().to_owned();
                if s["State"] == "retired" {
                    sent.remove(&id);
                } else {
                    sent.insert(id, s.clone());
                }
            }
            if let Some(r) = v.get("Inventory") {
                repos = r.clone()
            }
            if i >= legacy {
                q.items.push_back(v)
            }
            Ok(())
        })?;
        let acked = log.reader();
        let first = acked.offset("wire")?.max(legacy);
        if first < log.base() || first > log.next() {
            return Err("outbox sequence mismatch".into());
        }
        acked.commit("wire", first)?;
        q.first = first;
        q.items.drain(..(first - legacy.max(log.base())) as usize);
        q.reserved = q.items.iter().map(charge).sum();
        let queue = Arc::new((Mutex::new(q), Condvar::new()));
        let worker = queue.clone();
        let endpoint = if let Some(url) = c["url"].as_str() {
            let u = url::Url::parse(url)?;
            if u.scheme() != "https"
                || u.path() != "/"
                || u.query().is_some()
                || u.fragment().is_some()
                || !u.username().is_empty()
                || u.password().is_some()
            {
                return Err("invalid relay HTTPS origin".into());
            }
            u.join("/api/collector/batch")?.to_string()
        } else {
            format!("http://127.0.0.1:{}/api/collector/batch", port(c)?)
        };
        let mut builder = reqwest::blocking::Client::builder();
        if let Some(p) = c["ca"].as_str() {
            builder = builder.add_root_certificate(reqwest::Certificate::from_pem(&fs::read(p)?)?)
        }
        let http = builder
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .timeout(Duration::from_secs(5))
            .build()?;
        let activity_endpoint = (
            http.clone(),
            endpoint.replace("/api/collector/batch", "/api/collector/activity"),
        );
        thread::spawn(move || {
            let mut retry = None;
            let mut delay = 1;
            loop {
                let (first, count, body) = {
                    let q = worker
                        .1
                        .wait_while(worker.0.lock().unwrap(), |q| {
                            q.items.is_empty() || q.consent.is_none()
                        })
                        .unwrap();
                    let (scan, paths) = q.consent.unwrap();
                    if let Some((seq, mode, _, _)) = &retry {
                        if *seq != q.first || *mode != (scan, paths) {
                            retry = None;
                        }
                    }
                    if retry.is_none() {
                        let mut size = 0;
                        let list = q
                            .items
                            .iter()
                            .take(128)
                            .map(|v| permitted(v.clone(), scan, paths))
                            .take_while(|e| {
                                size += e.to_string().len() + 1;
                                size < 1_990_000
                            })
                            .collect::<Vec<_>>();
                        let body = serde_json::to_vec(
                            &json!({"First":q.first,"Floor":0,"Dropped":0,"Events":list}),
                        )
                        .unwrap();
                        retry = Some((q.first, (scan, paths), list.len(), body));
                    }
                    let (first, _, count, body) = retry.as_ref().unwrap();
                    (*first, *count, body.clone())
                };
                let send = || -> ResultHD<()> {
                    let stamp = now().to_string();
                    let mut bytes = [0; 16];
                    getrandom::fill(&mut bytes).map_err(|_| "random")?;
                    let nonce = hex(&bytes);
                    let sig = STANDARD.encode(
                        sk.sign(
                            message(&id, "/api/collector/batch", &stamp, &nonce, &body).as_bytes(),
                        )
                        .to_bytes(),
                    );
                    let reply = http
                        .post(&endpoint)
                        .header("HD-Device", &id)
                        .header("HD-Time", &stamp)
                        .header("HD-Nonce", &nonce)
                        .header("HD-Signature", &sig)
                        .body(body)
                        .send()?
                        .error_for_status()?;
                    let answer: Value = serde_json::from_reader(reply.take(65536))?;
                    let n = answer["next"].as_u64().ok_or("bad ack")?;
                    let proof =
                        STANDARD.decode(answer["receipt"].as_str().ok_or("unsigned ack")?)?;
                    server
                        .verify_strict(
                            ack(&sig, n).as_bytes(),
                            &Signature::from_slice(&proof).map_err(|_| "bad ack")?,
                        )
                        .map_err(|_| "wrong receiver")?;
                    if n != first + count as u64 || n <= first {
                        return Err("offset mismatch".into());
                    }
                    acked.commit("wire", n)?;
                    let mut q = worker.0.lock().unwrap();
                    q.first = n;
                    let released: u64 = q.items.drain(..count).map(|v| charge(&v)).sum();
                    q.reserved -= released;
                    Ok(())
                };
                if send().is_err() {
                    thread::sleep(Duration::from_secs(delay));
                    delay = (delay * 2).min(5);
                } else {
                    delay = 1;
                    retry = None;
                }
            }
        });
        Ok(Self {
            worker: Default::default(),
            limit,
            activity_endpoint,
            log,
            queue,
            sent,
            repos,
            last: 0,
        })
    }
    pub fn consent(&self, scan: bool, paths: bool) {
        self.queue.0.lock().unwrap().consent = Some((scan, paths));
        self.queue.1.notify_one();
    }
    pub fn heartbeat(&mut self) -> ResultHD<()> {
        if now() - self.last >= 5 {
            self.queue_events(vec![json!({"Heartbeat":now()})])?;
        }
        Ok(())
    }
    pub fn publish(&mut self, b: &Value, partial: bool) -> ResultHD<bool> {
        let mut events = vec![];
        let mut current = BTreeMap::new();
        for s in b["sessions"].as_array().unwrap() {
            let id = s["ID"].as_str().unwrap().to_owned();
            let changed = self.sent.get(&id).is_none_or(|prev| {
                if prev["State"] != s["State"] || prev["Rule"] != s["Rule"] {
                    return true;
                }
                let mut comparable = s.clone();
                comparable["At"] = prev["At"].clone();
                if comparable.get("FlagAt").is_some() {
                    facts::annotate(&mut comparable)
                }
                &comparable != prev
            });
            if changed {
                events.push(json!({"Session":s}))
            }
            current.insert(id, s.clone());
        }
        if !partial {
            for id in self.sent.keys().filter(|k| !current.contains_key(*k)) {
                events.push(json!({"Session":{"ID":id,"State":"retired","At":now()}}))
            }
            if self.repos != b["repositories"] {
                events.push(json!({"Inventory":b["repositories"]}));
            }
        }
        if events.is_empty() && now() - self.last >= 5 {
            events.push(json!({"Heartbeat":now()}))
        }
        if events.is_empty() {
            return Ok(true);
        }
        if !self.queue_events(events)? {
            return Ok(false);
        }
        if partial {
            self.sent.extend(current)
        } else {
            self.sent = current;
            self.repos = b["repositories"].clone();
        }
        Ok(true)
    }
    fn queue_events(&mut self, events: Vec<Value>) -> ResultHD<bool> {
        if events.iter().any(|e| e.to_string().len() > 1_980_000) {
            return Err("single outbox item exceeds wire budget".into());
        }
        let extra: u64 = events.iter().map(charge).sum();
        let (first, reserved) = {
            let q = self.queue.0.lock().unwrap();
            (q.first, q.reserved)
        };
        self.log.trim(self.limit, 86400, first)?;
        if extra > self.limit.saturating_sub(reserved) || !self.log.enqueue(&events, self.limit)? {
            eprintln!(
                "Outbox budget exhausted. Refused {} new events, retaining backlog.",
                events.len()
            );
            return Ok(false);
        }
        self.last = now();
        let mut q = self.queue.0.lock().unwrap();
        q.reserved += extra;
        q.items.extend(events);
        drop(q);
        self.queue.1.notify_one();
        Ok(true)
    }
}
#[derive(Default)]
struct Projection {
    rows: BTreeMap<String, Value>,
    repos: Vec<Value>,
}
impl Projection {
    fn apply(&mut self, v: &Value, _pending: bool) {
        if let Some(row) = v.get("Session") {
            let id = row["ID"].as_str().unwrap().to_string();
            if row["State"] == "retired" {
                self.rows.remove(&id);
            } else {
                self.rows.insert(id, row.clone());
            }
        }
        if let Some(list) = v["Inventory"].as_array() {
            self.repos = list.clone();
        }
    }
}
#[path = "nonces.rs"]
mod nonces;
struct Device {
    public: VerifyingKey,
    inner: Mutex<Peer>,
}
impl Device {
    fn new(p: Peer) -> Arc<Self> {
        Arc::new(Self {
            public: p.public,
            inner: Mutex::new(p),
        })
    }
}
type Devices = BTreeMap<String, Arc<Device>>;
struct Peer {
    public: VerifyingKey,
    reader: bool,
    revoked: bool,
    seen: i64,
    log: Option<Log>,
    state: Projection,
    saved: u64,
    nonces: nonces::Window,
}
pub struct Fleet {
    sharing: Mutex<activity::Sharing>,
    registry: Mutex<pairing::Registry>,
    pub port: u16,
    peers: Mutex<Devices>,
    folder: PathBuf,
    private: SigningKey,
    feed: history::Shared,
}
pub fn topic(v: &Value) -> ResultHD<String> {
    Ok(format!(
        "received-{}",
        hex(&decode(v.as_str().ok_or("invalid device key")?)?)
    ))
}
#[path = "pairing.rs"]
pub mod pairing;
fn restore(folder: &Path, pk: &[u8; 32], log: &Log, state: &mut Projection) -> ResultHD<u64> {
    let mut saved = 0;
    let r = log.reader();
    let snap = folder.join(format!("{}.projection.json", hex(pk)));
    if snap.try_exists()? {
        let envelope: Value = serde_json::from_slice(&fs::read(&snap)?)?;
        let data = &envelope["data"];
        saved = data["next"].as_u64().ok_or("missing peer cursor")?;
        if data["source"] != hex(pk)
            || saved <= log.base()
            || saved > log.next()
            || envelope["sha256"] != hex(&Sha256::digest(data.to_string()))
            || data["anchor"] != hex(&Sha256::digest(r.row(saved - 1)?.to_string()))
        {
            return Err("invalid peer checkpoint".into());
        }
        state.rows = serde_json::from_value(data["rows"].clone())?;
        state.repos = serde_json::from_value(data["repos"].clone())?;
    } else if log.base() > 0 {
        return Err("missing peer checkpoint".into());
    }
    for i in saved..log.next() {
        state.apply(&r.row(i)?, false);
    }
    Ok(saved)
}
impl Fleet {
    pub fn start(
        c: &Value,
        feed: history::Shared,
        stores: &mut BTreeMap<String, Log>,
    ) -> ResultHD<Self> {
        let folder = PathBuf::from(c["folder"].as_str().ok_or("receiver folder")?);
        let mut peers = BTreeMap::new();
        for kind in ["collectors", "readers"] {
            for (id, k) in c[kind].as_object().into_iter().flatten() {
                if id.is_empty()
                    || !id
                        .bytes()
                        .all(|c| c.is_ascii_alphanumeric() || b"_-".contains(&c))
                    || peers.contains_key(id)
                {
                    return Err("invalid or duplicate host id".into());
                }
                let pk = decode(k.as_str().ok_or("public key")?)?;
                let public = VerifyingKey::from_bytes(&pk).map_err(|_| "public key")?;
                if peers.values().any(|p: &Arc<Device>| p.public == public) {
                    return Err("reused device key".into());
                }
                let mut state = Projection::default();
                let mut saved = 0;
                let log = if let Some(log) = stores.remove(&topic(k)?) {
                    if folder.join(hex(&pk)).exists() {
                        return Err("refusing to bypass legacy receiver state".into());
                    }
                    saved = restore(&folder, &pk, &log, &mut state)?;
                    log
                } else {
                    Log::open(&folder.join(hex(&pk)), "received", |_, v| {
                        state.apply(&v, false);
                        Ok(())
                    })?
                };
                let revoked = folder.join(format!("{}.revoked", hex(&pk))).try_exists()?;
                peers.insert(
                    id.clone(),
                    Device::new(Peer {
                        public,
                        reader: kind == "readers",
                        revoked,
                        seen: 0,
                        log: Some(log),
                        state,
                        saved,
                        nonces: nonces::Window::open(&folder, &hex(&pk))?,
                    }),
                );
            }
        }
        Ok(Self {
            sharing: Default::default(),
            registry: Mutex::new(pairing::Registry::load(&folder, stores, &mut peers)?),
            port: port(c)?,
            peers: Mutex::new(peers),
            folder,
            private: key(c)?,
            feed,
        })
    }
    fn snapshot(&self) -> Devices {
        self.peers.lock().unwrap().clone()
    }
    pub fn info(&self) -> Vec<Value> {
        self.snapshot().iter().map(|(id,dev)|{let p=dev.inner.lock().unwrap();json!({"id":id,"at":p.seen,"revoked":p.revoked,"reader":p.reader,"next":p.log.as_ref().map_or(0,Log::next)})}).collect()
    }
    pub fn revoke(&self, id: &str) -> Result<(), u16> {
        let dev = self.peers.lock().unwrap().get(id).cloned().ok_or(404u16)?;
        let mut guard = dev.inner.lock().unwrap();
        let peer = &mut *guard;
        let file = self
            .folder
            .join(format!("{}.revoked", hex(peer.public.as_bytes())));
        commit(&mut peer.revoked, || atomic(&file, b"revoked"))?;
        peer.log.take();
        peer.state = Projection::default();
        self.sharing.lock().unwrap().forget(&peer.public, None);
        Ok(())
    }
    pub fn ingest(&self, path: &str, h: HeaderMap, body: &[u8]) -> Result<Value, u16> {
        let field = |name: &str| h.get(name).and_then(|v| v.to_str().ok()).ok_or(401u16);
        let id = field("hd-device")?;
        let time = field("hd-time")?;
        let nonce = field("hd-nonce")?;
        let sig = field("hd-signature")?;
        if time.parse::<i64>().map_err(|_| 401u16)?.abs_diff(now()) > 60
            || nonce.len() != 32
            || !nonce.bytes().all(|c| c.is_ascii_hexdigit())
        {
            return Err(401);
        }
        let dev = {
            let peers = self.peers.lock().unwrap();
            peers
                .get(id)
                .or_else(|| peers.values().find(|p| hex(p.public.as_bytes()) == id))
                .cloned()
                .ok_or(401u16)?
        };
        let mut guard = dev.inner.lock().unwrap();
        let p = &mut *guard;
        if p.revoked || p.reader != (path == "/api/reader/board") {
            return Err(403);
        }
        let signature = Signature::from_slice(&STANDARD.decode(sig).map_err(|_| 401u16)?)
            .map_err(|_| 401u16)?;
        p.public
            .verify_strict(message(id, path, time, nonce, body).as_bytes(), &signature)
            .map_err(|_| 401u16)?;
        p.nonces.accept(nonce, now())?;
        if path == "/api/collector/activity" {
            return self.accept_activity(p, body, sig);
        }
        if p.reader {
            drop(guard);
            let b = self.feed.state.lock().unwrap();
            let rows: Vec<_> = b.snapshot["sessions"]
                .as_array()
                .into_iter()
                .flatten()
                .map(facts::reader)
                .collect();
            return Ok(
                json!({"at":now(),"sessions":rows,"pullRequests":b.github.values().map(github::counts).collect::<Vec<_>>()}),
            );
        }
        let log = p.log.as_mut().ok_or(503u16)?;
        if path.ends_with("/status") {
            return Ok(json!({"status":"approved","next":log.next()}));
        }
        let v: Value = serde_json::from_slice(body).map_err(|_| 400u16)?;
        let first = v["First"].as_u64().ok_or(400u16)?;
        let events = v["Events"].as_array().ok_or(400u16)?;
        if first > log.next() {
            return Err(409);
        }
        if events.len() > 128 || v["Dropped"] != 0 || v["Floor"] != 0 {
            return Err(400);
        }
        for e in events {
            if e.as_object().is_none_or(|o| o.len() != 1) {
                return Err(400);
            }
            if let Some(s) = e.get("Session") {
                if s.get("Doing").is_some()
                    || s.get("ConfigEmail").is_some()
                    || s.get("_source").is_some()
                    || !s["ID"].as_str().is_some_and(|id| {
                        !id.is_empty()
                            && id.len() <= 128
                            && id
                                .bytes()
                                .all(|b| b.is_ascii_alphanumeric() || b"._-".contains(&b))
                    })
                    || !s["State"].is_string()
                {
                    return Err(400);
                }
                if s["State"] != "retired"
                    && (!s["Rule"].is_string()
                        || !s["CLI"].is_string()
                        || !s["Usage"]["Tokens"].is_number()
                        || !s["At"].is_i64())
                {
                    return Err(400);
                }
            } else if let Some(rs) = e["Inventory"].as_array() {
                for r in rs {
                    if !r["path"].is_string() || !r["trees"].is_array() || !r["branches"].is_array()
                    {
                        return Err(400);
                    }
                }
            } else if !e["Heartbeat"].is_number() {
                return Err(400);
            }
        }
        let skip = (log.next() - first).min(events.len() as u64) as usize;
        let new = &events[skip..];
        log.append(new).map_err(|_| 503u16)?;
        for e in new {
            if e["Session"]["State"] == "retired" {
                self.sharing
                    .lock()
                    .unwrap()
                    .forget(&p.public, e["Session"]["ID"].as_str())
            }
            p.state.apply(e, true)
        }
        p.seen = now();
        let n = log.next();
        Ok(
            json!({"status":"approved","next":n,"receipt":STANDARD.encode(self.private.sign(ack(sig,n).as_bytes()).to_bytes())}),
        )
    }
    pub fn merge(&self, b: &mut Value, history: &mut history::History) -> ResultHD<()> {
        self.sharing.lock().unwrap().expire();
        let applied = history.feed.state.lock().unwrap().applied.clone();
        for (host, dev) in self.snapshot().iter() {
            let mut guard = dev.inner.lock().unwrap();
            let p = &mut *guard;
            if p.reader || p.revoked {
                continue;
            }
            let stale = now() - p.seen > 15;
            let convert = |mut row: Value| {
                row["ID"] = json!(format!("{host}:{}", row["ID"].as_str().unwrap()));
                row["Host"] = json!(host);
                for k in ["Worktree", "Repository", "Checkout"] {
                    if let Some(s) = row[k].as_str().filter(|s| !s.is_empty()) {
                        row[k] = json!(format!("{host}:{s}"))
                    }
                }
                row
            };
            let log = p.log.as_mut().ok_or("missing device store")?;
            let r = log.reader();
            let key = hex(p.public.as_bytes());
            let mut cursor = r
                .offset("board")?
                .max(applied.get(&key).copied().unwrap_or_default());
            while cursor < log.next() {
                let mut changes = vec![];
                let end = (cursor + 128).min(log.next());
                for i in cursor..end {
                    if let Some(s) = r.row(i)?.get("Session") {
                        let mut v = convert(s.clone());
                        v["_source"] = json!([key, i + 1]);
                        changes.push(v)
                    }
                }
                history.remote(&changes)?;
                r.commit("board", end)?;
                cursor = end;
            }
            r.commit("board", cursor)?;
            if log.is_segmented() {
                if cursor > p.saved && (cursor - p.saved >= 4096 || log.bytes()? >= 768 << 20) {
                    let data = json!({"source":key,"next":cursor,"anchor":hex(&Sha256::digest(r.row(cursor-1)?.to_string())),"rows":p.state.rows,"repos":p.state.repos});
                    let snap = self.folder.join(format!("{key}.projection.json"));
                    atomic(
                        &snap,
                        &serde_json::to_vec(
                            &json!({"sha256":hex(&Sha256::digest(data.to_string())),"data":data}),
                        )?,
                    )?;
                    p.saved = cursor;
                }
                log.trim(1 << 30, 30 * 86400, p.saved.saturating_sub(1))?;
            }
            if stale {
                b["warnings"]
                    .as_array_mut()
                    .unwrap()
                    .push(json!(format!("{host} collector stale")))
            }
            for mut row in p.state.rows.values().cloned().map(convert) {
                if stale {
                    row["State"] = json!("collector-stale");
                    row["Rule"] = json!("collector.silent");
                    row["Since"] = json!(p.seen + 15)
                }
                b["sessions"].as_array_mut().unwrap().push(row)
            }
            for mut r in p.state.repos.clone() {
                r["host"] = json!(host);
                r["device"] = json!(key);
                for owner in r["owners"].as_array_mut().into_iter().flatten() {
                    if let Some(name) = owner.as_str() {
                        *owner = json!(format!("{host}:{name}"))
                    }
                }
                r["path"] = json!(format!("{host}:{}", r["path"].as_str().unwrap_or("")));
                for t in r["trees"].as_array_mut().into_iter().flatten() {
                    if t.is_object() {
                        t["path"] = json!(format!("{host}:{}", t["path"].as_str().unwrap_or("")))
                    }
                }
                b["repositories"].as_array_mut().unwrap().push(r);
            }
        }
        Ok(())
    }
}

fn commit(flag: &mut bool, save: impl FnOnce() -> io::Result<()>) -> Result<(), u16> {
    save().map_err(|_| 503u16)?;
    *flag = true;
    Ok(())
}
#[test]
fn recovery() {
    let cases: Value = serde_json::from_str(include_str!(
        "../../../../contracts/v1/server/store-recovery.json"
    ))
    .unwrap();
    for c in cases.as_array().unwrap() {
        let mut states = c["devices"]
            .as_array()
            .unwrap()
            .iter()
            .map(|k| (k.as_str().unwrap(), false))
            .collect::<BTreeMap<_, _>>();
        for step in c["steps"].as_array().unwrap() {
            let result = states
                .get_mut(step["revoke"].as_str().unwrap())
                .ok_or(404u16)
                .and_then(|flag| {
                    commit(flag, || {
                        if step["disk"] == "full" {
                            Err(io::ErrorKind::StorageFull.into())
                        } else {
                            Ok(())
                        }
                    })
                });
            assert_eq!(
                result.map(|_| 303).unwrap_or_else(|n| n) as u64,
                step["status"]
            );
        }
        for (id, v) in c["after"].as_object().into_iter().flatten() {
            assert_eq!(states[id.as_str()], v == "revoked")
        }
    }
}
