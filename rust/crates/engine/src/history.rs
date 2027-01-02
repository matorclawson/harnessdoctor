use super::*;
use hd_journal::Log;
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, VecDeque};
use tokio::sync::watch;
pub type Shared = Arc<Feed>;
pub struct Feed {
    pub state: Mutex<Board>,
    pub tx: watch::Sender<u64>,
}
#[derive(Default)]
pub struct Board {
    pub snapshot: Value,
    pub repos: Value,
    pub github: BTreeMap<String, Value>,
    pub details: BTreeMap<String, Value>,
    pub cursor: u64,
    pub gaps: std::sync::atomic::AtomicU64,
    pub restored: u64,
    reader: Option<hd_journal::Reader>,
    pub applied: BTreeMap<String, u64>,
    replay: VecDeque<Value>,
    events: VecDeque<Value>,
    last: BTreeMap<String, Value>,
}
pub struct History {
    pub feed: Shared,
    log: Option<Log>,
    repository_log: Option<Log>,
    worked: summary::Worked,
    pub peers: BTreeMap<String, Log>,
    checkpoint: Option<PathBuf>,
    saved: u64,
}
fn keep(q: &mut VecDeque<Value>, v: Value, size: usize) {
    if q.len() >= size {
        q.pop_front();
    }
    q.push_back(v)
}
fn push(v: &mut Value, item: Value) {
    let a = v.as_array_mut().unwrap();
    if a.len() >= 96 {
        a.remove(0);
    }
    a.push(item)
}
fn digest(v: &Value) -> String {
    format!("{:x}", Sha256::digest(v.to_string()))
}
impl Board {
    /// The cursor that matches `snapshot`'s rows. `cursor` runs ahead of them
    /// between applying changes and publishing the next sample, and a client
    /// that watched from there would never be sent those changes.
    pub fn rows_cursor(&self) -> u64 {
        match self.snapshot["cursor"].as_u64() {
            // The placeholder before the first sample carries no time.
            Some(n) if !self.snapshot["at"].is_null() => n,
            _ => self.cursor,
        }
    }
    fn apply(&mut self, mut v: Value) {
        facts::annotate(&mut v);
        if let Some(src) = v.as_object_mut().and_then(|obj| obj.remove("_source")) {
            if let (Some(k), Some(n)) = (src[0].as_str(), src[1].as_u64()) {
                self.applied.insert(k.to_owned(), n);
            }
        }
        self.cursor += 1;
        let id = v["ID"].as_str().unwrap().to_string();
        let old = self.last.get(&id);
        let change = old.is_none_or(|p| {
            p["State"] != v["State"]
                || p["Rule"] != v["Rule"]
                || p["Head"] != v["Head"]
                || p["Branch"] != v["Branch"]
        });
        if change {
            keep(
                &mut self.events,
                json!({"id":id,"at":v["At"],"state":v["State"],"rule":v["Rule"],"branch":v["Branch"],"head":v["Head"],"cursor":self.cursor}),
                512,
            );
        }
        if v["State"] == "retired" {
            self.last.remove(&id);
            self.details.remove(&id);
        } else {
            let d = self
                .details
                .entry(id.clone())
                .or_insert_with(|| json!({"History":[],"Points":[]}));
            if change {
                push(
                    &mut d["History"],
                    json!({"At":v["At"],"State":v["State"],"Rule":v["Rule"],"Hash":v["Hash"]}),
                );
            }
            if v["Usage"]["At"].as_i64().unwrap_or(0) > 0
                && old.is_none_or(|s| s["Usage"]["At"] != v["Usage"]["At"])
            {
                push(
                    &mut d["Points"],
                    json!({"At":v["Usage"]["At"],"Tokens":v["Usage"]["Tokens"]}),
                );
            }
            d["Session"] = v.clone();
            self.last.insert(id, v.clone());
        }
        keep(&mut self.replay, v, 512);
    }
    pub fn page(&self, from: u64) -> Result<Value, Value> {
        let hot = self.cursor.saturating_sub(self.replay.len() as u64);
        let error = |code: &str, oldest: Option<u64>| {
            self.gaps.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
            json!({"code":code,"requested":from,"oldestAvailable":oldest,"current":self.cursor,"snapshot":"/api/sessions","retryable":code=="retained_read_failed"})
        };
        let base = match &self.reader {
            Some(r) => r.base().map_err(|_| error("retained_read_failed", None))?,
            None => hot,
        };
        let n = self
            .cursor
            .checked_sub(from)
            .ok_or_else(|| error("cursor_ahead", Some(base)))?;
        if from < base {
            return Err(error("cursor_expired", Some(base)));
        }
        if n > self.replay.len() as u64 {
            let r = self
                .reader
                .as_ref()
                .ok_or_else(|| error("cursor_expired", Some(base)))?;
            let mut rows = Vec::new();
            for i in from..from + n.min(128) {
                let mut row = r
                    .row(i)
                    .map_err(|_| error("retained_read_failed", Some(base)))?;
                row.as_object_mut()
                    .ok_or_else(|| error("retained_read_failed", Some(base)))?
                    .remove("_source");
                rows.push(row);
            }
            return Ok(json!({"cursor":from+rows.len() as u64,"changes":rows}));
        }
        let rows: Vec<_> = self
            .replay
            .range(self.replay.len() - n as usize..)
            .take(128)
            .collect();
        Ok(json!({"cursor":from+rows.len() as u64,"changes":rows}))
    }
}
impl History {
    #[cfg(test)]
    pub fn open(path: Option<PathBuf>) -> ResultHD<Self> {
        Self::start(path, &Value::Null)
    }
    pub fn start(path: Option<PathBuf>, cfg: &Value) -> ResultHD<Self> {
        let mut peers = BTreeMap::new();
        let mut checkpoint = None;
        let mut b = Board {
            snapshot: json!({"sessions":[],"cursor":0,"warnings":["Starting collector"]}),
            repos: json!({"Version":0,"Repos":[]}),
            ..Default::default()
        };
        let mut repository_log = None;
        let log = if let Some(path) = path {
            let mut p = path.clone();
            if path.is_file() && fs::File::open(&path)?.bytes().next().transpose()? == Some(b'{') {
                let v: Value = serde_json::from_slice(&fs::read(&path)?)?;
                if v["sha256"] != digest(&v["payload"]) || v["payload"]["version"] != 2 {
                    return Err("invalid previous history".into());
                }
                b.events = serde_json::from_value(v["payload"]["events"].clone())?;
                p = path.with_added_extension("v3");
            }
            let (log, repo_log) = if cfg["segmented"] == true {
                let mut topics = vec![
                    "seat-observations".into(),
                    "repository-changes".into(),
                    "seat-alerts".into(),
                ];
                if cfg["receiver"].is_object() {
                    // Preserve the exact topic declaration of pre-v7 stores. New collectors
                    // get separate journals so retired sequences can never alias new ones.
                    let marker = p.with_added_extension("receipt-layout");
                    if marker.try_exists()? {
                        if fs::read(&marker)? != b"key-v1" {
                            return Err("unknown receipt layout".into());
                        }
                    } else if p.join("journal.v1").try_exists()? {
                        topics.extend((0..32).map(|n| format!("enrolled-{n}")));
                    } else {
                        if p.try_exists()? && fs::read_dir(&p)?.next().is_some() {
                            return Err("refusing nonempty history directory".into());
                        }
                        atomic(&marker, b"key-v1")?;
                    }
                }
                for k in ["collectors", "readers"] {
                    for key in cfg["receiver"][k]
                        .as_object()
                        .into_iter()
                        .flat_map(|m| m.values())
                    {
                        topics.push(relay::topic(key)?);
                    }
                }
                peers = Log::segmented(&p, &topics)?;
                let seats = peers.remove("seat-observations").unwrap();
                let repos = peers.remove("repository-changes").unwrap();
                let snap = p.join("projection.json");
                let r = seats.reader();
                let mut from = seats.base();
                if snap.try_exists()? {
                    let file: Value = serde_json::from_slice(&fs::read(&snap)?)?;
                    let data = &file["data"];
                    let n = data["cursor"].as_u64().ok_or("missing checkpoint cursor")?;
                    if file["sha256"] != digest(data)
                        || n == 0
                        || n > seats.next()
                        || n <= seats.base()
                        || data["anchor"] != digest(&r.row(n - 1)?)
                    {
                        return Err("invalid projection checkpoint".into());
                    }
                    b.last = serde_json::from_value(data["last"].clone())?;
                    b.events = serde_json::from_value(data["events"].clone())?;
                    b.details = serde_json::from_value(data["details"].clone())?;
                    b.applied = serde_json::from_value(data["applied"].clone())?;
                    b.replay = serde_json::from_value(data["hot"].clone())?;
                    from = n;
                    b.restored = n;
                } else if from > 0 {
                    return Err("missing projection checkpoint".into());
                }
                b.cursor = from;
                for i in from..seats.next() {
                    let row = r.row(i)?;
                    if !row["ID"].is_string() || !row["State"].is_string() {
                        return Err("invalid seat".into());
                    }
                    b.apply(row)
                }
                checkpoint = Some(snap);
                (seats, repos)
            } else {
                let log = Log::open(&p, "seat-observations", |i, row| {
                    b.cursor = i;
                    if !row["ID"].is_string() || !row["State"].is_string() {
                        return Err(io::Error::other("invalid seat"));
                    }
                    b.apply(row);
                    Ok(())
                })?;
                let repos =
                    Log::open(&p.join("repositories"), "repository-changes", |_, _| Ok(()))?;
                (log, repos)
            };
            b.cursor = log.next();
            b.reader = Some(log.reader());
            let mut timeline = VecDeque::new();
            let rr = repo_log.reader();
            for i in repo_log.base().max(repo_log.next().saturating_sub(96))..repo_log.next() {
                let event = rr.row(i)?;
                if let Some(version) = event["version"].as_u64() {
                    b.repos["Version"] = json!(version);
                    b.repos["digest"] = event["digest"].clone();
                    for item in event["changes"].as_array().into_iter().flatten() {
                        keep(&mut timeline, item.clone(), 96)
                    }
                } else {
                    keep(&mut timeline, event, 96)
                }
            }
            b.repos["History"] = json!(timeline);
            repository_log = Some(repo_log);
            Some(log)
        } else {
            None
        };
        let (tx, _) = watch::channel(0);
        Ok(Self {
            worked: Default::default(),
            peers,
            checkpoint,
            saved: b.restored,
            feed: Arc::new(Feed {
                state: Mutex::new(b),
                tx,
            }),
            log,
            repository_log,
        })
    }
    pub fn remote(&mut self, rows: &[Value]) -> ResultHD<()> {
        if rows.is_empty() {
            return Ok(());
        }
        if let Some(l) = self.log.as_mut() {
            l.append(rows)?
        }
        let mut b = self.feed.state.lock().unwrap();
        for v in rows {
            b.apply(v.clone())
        }
        Ok(())
    }
    pub fn update(&mut self, v: &mut Value) -> ResultHD<Vec<Value>> {
        self.record(v, true, false)
    }
    pub fn record(&mut self, v: &mut Value, serve: bool, partial: bool) -> ResultHD<Vec<Value>> {
        debug_assert!(!serve || !partial);
        let mut next = vec![];
        let mut live = std::collections::HashSet::new();
        let at = v["at"].clone();
        let mut b = self.feed.state.lock().unwrap();
        for s in v["sessions"].as_array_mut().unwrap() {
            let id = s["ID"].as_str().unwrap().to_string();
            live.insert(id.clone());
            let prev = b.last.get(&id);
            if !s["Since"].is_number() {
                s["Since"] = prev
                    .filter(|o| o["State"] == s["State"])
                    .map_or(at.clone(), |o| o["Since"].clone())
            }
            facts::annotate(s);
            if let Some(old) = prev {
                let sampled = s["At"].take();
                s["At"] = old["At"].clone();
                facts::annotate(s);
                let same = old == s;
                s["At"] = sampled;
                facts::annotate(s);
                if same {
                    continue;
                }
            }
            next.push(s.clone());
        }
        if !partial {
            for id in b.last.keys().filter(|id| !live.contains(*id)) {
                next.push(json!({"ID":id,"State":"retired","At":at}))
            }
        }
        drop(b);
        if let Some(l) = self.log.as_mut() {
            l.append(&next)?;
            if !l.is_segmented() {
                l.trim(1 << 30, 30 * 86400, l.next().saturating_sub(1))?
            }
        }
        b = self.feed.state.lock().unwrap();
        for s in &next {
            if !serve && self.checkpoint.is_none() {
                let id = s["ID"].as_str().unwrap();
                if s["State"] == "retired" {
                    b.last.remove(id);
                } else {
                    b.last.insert(id.into(), s.clone());
                }
                b.cursor += 1;
            } else {
                b.apply(s.clone())
            }
        }
        if !partial {
            if let Some(d) = v.as_object_mut().unwrap().remove("details") {
                b.details = serde_json::from_value(d)?;
            }
            let mut repos = v
                .as_object_mut()
                .unwrap()
                .remove("repos")
                .unwrap_or_else(|| repo::project(v));
            if v["demo"] != true {
                self.worked.apply(&mut repos);
            }
            github::enrich(&mut repos, &b.github);
            let old = &b.repos;
            if old["Repos"] != repos["Repos"]
                || old["Off"] != repos["Off"]
                || old["Unmapped"] != repos["Unmapped"]
                || old["Version"] == 0
            {
                let signature = digest(&json!([repos["Repos"], repos["Off"], repos["Unmapped"]]));
                let renewed = old["digest"] == signature;
                repos["Version"] =
                    json!(old["Version"].as_u64().unwrap_or(0) + u64::from(!renewed));
                repos["digest"] = json!(signature);
                if v["demo"] != true {
                    let mut hist = old["History"].as_array().cloned().unwrap_or_default();
                    let before = hist.len();
                    for r in repos["Repos"].as_array().into_iter().flatten() {
                        let was = old["Repos"]
                            .as_array()
                            .into_iter()
                            .flatten()
                            .find(|a| a["ID"] == r["ID"]);
                        if was.is_none_or(|p| {
                            p["Branches"] != r["Branches"] || p["Trees"] != r["Trees"]
                        }) {
                            hist.push(json!({"RepoID":r["ID"],"Repo":r["Name"],"At":at,"Detail":if was.is_none(){"Repository observed"}else{"Branch or worktree changed"}}));
                        }
                    }
                    if renewed {
                        hist.truncate(before);
                    } else {
                        drop(b);
                        if let Some(log) = self.repository_log.as_mut() {
                            log.append(&[json!({"version":repos["Version"],"digest":signature,"changes":&hist[before..]})])?;
                            log.trim(64 << 20, 30 * 86400, log.next().saturating_sub(96))?;
                        }
                        b = self.feed.state.lock().unwrap();
                    }
                    hist.drain(..hist.len().saturating_sub(96));
                    repos["History"] = json!(hist);
                }
                b.repos = repos;
            }
            if serve {
                v["cursor"] = json!(b.cursor);
                v["events"] = json!(b.events);
                b.snapshot = v.clone();
            }
        }
        if let Some(path) = &self.checkpoint {
            if b.cursor >= self.saved + 4096
                || (b.cursor > self.saved && self.log.as_ref().unwrap().bytes()? >= 768 << 20)
            {
                let data = json!({"cursor":b.cursor,"anchor":digest(&b.reader.as_ref().unwrap().row(b.cursor-1)?),"events":b.events,"applied":b.applied,"last":b.last,"details":b.details,"hot":b.replay});
                atomic(
                    path,
                    &serde_json::to_vec(&json!({"sha256":digest(&data),"data":data}))?,
                )?;
                self.saved = b.cursor;
            }
        }
        drop(b);
        if let Some(l) = self.log.as_mut().filter(|l| l.is_segmented()) {
            l.trim(1 << 30, 30 * 86400, self.saved.saturating_sub(1))?
        }
        self.feed.tx.send_modify(|n| *n = n.wrapping_add(1));
        Ok(next)
    }
}
pub fn demo() -> Value {
    static DEMO: std::sync::OnceLock<Value> = std::sync::OnceLock::new();
    DEMO.get_or_init(|| {
        let mut v: Value =
            serde_json::from_str(include_str!("../../../../config/demo.json")).unwrap();
        let delta = now() - v["at"].as_i64().unwrap();
        fn shift(v: &mut Value, delta: i64) {
            match v {
                Value::Object(map) => {
                    for (k, i) in map {
                        if matches!(
                            k.as_str(),
                            "Since"
                                | "At"
                                | "Activity"
                                | "Oldest"
                                | "ScannedAt"
                                | "CheckedAt"
                                | "Started"
                        ) && i.as_i64().unwrap_or(0) > 0
                        {
                            *i = json!(i.as_i64().unwrap() + delta)
                        } else {
                            shift(i, delta)
                        }
                    }
                }
                Value::Array(a) => {
                    for i in a {
                        shift(i, delta)
                    }
                }
                _ => {}
            }
        }
        shift(&mut v, delta);
        v["warnings"] = json!([]);
        v["repositories"] = json!([]);
        v
    })
    .clone()
}
#[test]
fn replay() {
    let mut h = History::open(None).unwrap();
    let rows: Vec<_> = (0..130)
        .map(|n| json!({"ID":n.to_string(),"At":1,"State":"working","Usage":{"At":1}}))
        .collect();
    let mut v = json!({"sessions":rows,"repositories":[],"at":1});
    h.update(&mut v).unwrap();
    v["at"] = json!(-100);
    h.update(&mut v).unwrap();
    let b = h.feed.state.lock().unwrap();
    assert_eq!(b.cursor, 130);
    assert_eq!(b.page(0).unwrap()["cursor"], 128);
    assert_eq!(b.page(128).unwrap()["changes"].as_array().unwrap().len(), 2);
    assert!(b.page(131).unwrap_err()["code"] == "cursor_ahead");
}

#[test]
fn rows_and_their_cursor_stay_together() {
    let mut h = History::open(None).unwrap();
    let row = |state: &str| json!({"ID":"a","At":1,"State":state,"Usage":{"At":1}});
    h.update(&mut json!({"sessions":[row("working")],"repositories":[],"at":1}))
        .unwrap();
    h.remote(&[row("idle-ok")]).unwrap();
    let b = h.feed.state.lock().unwrap();
    assert_eq!(b.snapshot["sessions"][0]["State"], "working");
    assert_eq!(b.rows_cursor(), 1);
    let missed = b.page(b.rows_cursor()).unwrap();
    assert_eq!(missed["changes"][0]["State"], "idle-ok");
}

#[test]
fn disk_page_beyond_cache() {
    let root = env::temp_dir().join(format!(
        "ac.zeo.harnessdoctor.replay-{}",
        std::process::id()
    ));
    let mut h = History::open(Some(root.clone())).unwrap();
    let rows: Vec<_> = (0..700)
        .map(|n| json!({"ID":n.to_string(),"State":"working","At":n,"_source":["example",n+1]}))
        .collect();
    h.remote(&rows).unwrap();
    drop(h);
    let h = History::open(Some(root.clone())).unwrap();
    let b = h.feed.state.lock().unwrap();
    assert_eq!(b.replay.len(), 512);
    let v = b.page(0).unwrap();
    assert_eq!(v["cursor"], 128);
    assert!(v["changes"][0].get("_source").is_none());
    assert_eq!(b.applied["example"], 700);
    drop(b);
    drop(h);
    fs::remove_dir_all(root).unwrap()
}

#[test]
fn segmented_snapshot_and_tail() {
    let dir = env::temp_dir().join(format!(
        "ac.zeo.harnessdoctor.snapshot-{}",
        std::process::id()
    ));
    let cfg = json!({"segmented":true});
    let open = || History::start(Some(dir.clone()), &cfg);
    let mut h = open().unwrap();
    let rows: Vec<_> = (1..=4096)
        .map(|i| json!({"ID":"a","State":"working","At":i,"Since":1,"_source":["peer",i]}))
        .collect();
    h.remote(&rows).unwrap();
    let mut snapshot = json!({"sessions":[{"ID":"a","State":"working","At":4096,"Since":1}],"repositories":[],"at":4096});
    h.update(&mut snapshot).unwrap();
    let saved = h.saved;
    assert!(saved >= 4096);
    let version = h.feed.state.lock().unwrap().repos["Version"].clone();
    h.remote(&[json!({"ID":"a","State":"idle-ok","At":4097,"_source":["peer",4097]})])
        .unwrap();
    drop(h);
    let h = open().unwrap();
    {
        let b = h.feed.state.lock().unwrap();
        assert_eq!(b.restored, saved);
        assert_eq!(b.cursor, saved + 1);
        assert_eq!(b.last["a"]["State"], "idle-ok");
        assert_eq!(b.applied["peer"], 4097);
        assert_eq!(b.repos["Version"], version);
        assert_eq!(b.page(0).unwrap()["cursor"], 128);
        assert_eq!(b.page(saved + 2).unwrap_err()["code"], "cursor_ahead");
        assert_eq!(b.gaps.load(std::sync::atomic::Ordering::Relaxed), 1);
    }
    drop(h);
    fs::write(dir.join("projection.json"), "{}").unwrap();
    assert!(open().is_err());
    fs::remove_dir_all(dir).unwrap()
}

#[test]
fn distinguish_expired_and_unreadable() {
    let mut b = Board {
        cursor: 2,
        ..Default::default()
    };
    assert_eq!(b.page(0).unwrap_err()["code"], "cursor_expired");
    let dir = env::temp_dir().join(format!(
        "ac.zeo.harnessdoctor.unreadable-{}",
        std::process::id()
    ));
    let log = Log::open(&dir, "test", |_, _| Ok(())).unwrap();
    b.reader = Some(log.reader());
    assert_eq!(b.page(0).unwrap_err()["code"], "retained_read_failed");
    drop(b);
    drop(log);
    fs::remove_dir_all(dir).unwrap()
}

#[test]
fn delta_preserves_absent_sessions_until_reconciliation() {
    let mut history = History::open(None).unwrap();
    let mut initial = json!({"at":1,"repositories":[],"sessions":[
        {"ID":"one","At":1,"State":"working"},{"ID":"two","At":1,"State":"working"}]});
    history.record(&mut initial, false, false).unwrap();
    let mut single = json!({"at":2,"sessions":[{"ID":"one","At":2,"State":"idle-ok"}]});
    assert_eq!(history.record(&mut single, false, true).unwrap().len(), 1);
    assert_eq!(
        history.feed.state.lock().unwrap().last["two"]["State"],
        "working"
    );
    single["repositories"] = json!([]);
    let changes = history.record(&mut single, false, false).unwrap();
    assert_eq!(changes.len(), 1);
    assert_eq!(changes[0]["ID"], "two");
    assert_eq!(changes[0]["State"], "retired");
}
