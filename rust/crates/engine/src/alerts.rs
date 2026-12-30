//! Optional local handoff. Only the supervised inbox bridge owns external credentials.
use super::*;
use hd_journal::Log;
use sha2::{Digest, Sha256};
use std::collections::BTreeMap;
pub struct Alerts {
    log: Log,
    recipient: String,
    source: String,
    delay: i64,
    sent: BTreeMap<String, i64>,
    notify: std::sync::mpsc::SyncSender<()>,
}
fn important(state: &str) -> bool {
    matches!(
        state,
        "gone"
            | "auth-required"
            | "quota-exhausted"
            | "collector-stale"
            | "collector-revoked"
            | "stale"
            | "idle-owing"
            | "waiting-for-approval"
            | "context-heavy"
            | "looping"
    )
}
fn event(source: &str, seq: u64, recipient: &str, row: &Value) -> Value {
    let seat = &row["ID"];
    let since = &row["Since"];
    let state = &row["State"];
    let rule = "attention-v1";
    let seed = json!([
        "ac.zeo.harnessdoctor.alert",
        source,
        seq,
        rule,
        recipient,
        seat,
        since,
        state
    ]);
    let id = format!("{:x}", Sha256::digest(seed.to_string()));
    json!({"id":id,"seat":seat,"since":since,"state":state,"recipient":recipient,"source":source,"sequence":seq,"ruleVersion":rule})
}
fn dispatch(
    reader: &hd_journal::Reader,
    mut deliver: impl FnMut(&Value) -> ResultHD<()>,
) -> ResultHD<()> {
    let mut i = reader.offset("inbox")?;
    let end = reader.end()?;
    if i < reader.base()? || i > end {
        return Err("alert cursor out of range".into());
    }
    while i < end {
        let data = reader.row(i)?;
        deliver(&data)?;
        i += 1;
        reader.commit("inbox", i)?;
    }
    Ok(())
}
impl Alerts {
    pub fn start(cfg: &Value, logs: &mut BTreeMap<String, Log>) -> ResultHD<Option<Self>> {
        let Some(sink) = cfg.get("alertSink") else {
            return Ok(None);
        };
        let mut log = logs
            .remove("seat-alerts")
            .ok_or("alerts require segmented receiver")?;
        let field = |name: &str| {
            sink[name]
                .as_str()
                .filter(|s| {
                    !s.is_empty()
                        && s.len() <= 128
                        && s.bytes()
                            .all(|b| b.is_ascii_alphanumeric() || b"._-".contains(&b))
                })
                .map(str::to_owned)
                .ok_or("invalid alert identity")
        };
        let recipient = field("recipient")?;
        let source = field("source")?;
        let port = sink["port"]
            .as_u64()
            .filter(|n| (1024..=65535).contains(n))
            .ok_or("invalid local alert port")?;
        let source = format!("{source}@{port}");
        let url = format!("http://127.0.0.1:{port}/alerts");
        let http = reqwest::blocking::Client::builder()
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .timeout(Duration::from_secs(3))
            .build()?;
        let reader = log.reader();
        let mut sent = BTreeMap::new();
        for i in log.base()..log.next() {
            let v = reader.row(i)?;
            if v["recipient"] != recipient || v["source"] != source || v["sequence"] != i {
                return Err("alert destination or sequence changed".into());
            }
            sent.insert(
                v["seat"].as_str().ok_or("missing alert seat")?.to_owned(),
                v["since"].as_i64().ok_or("missing alert time")?,
            );
        }
        let (tx, rx) = std::sync::mpsc::sync_channel(1);
        thread::spawn(move || {
            let mut delay = 1;
            loop {
                let result = dispatch(&reader, |v| {
                    let id = v["id"].as_str().ok_or("invalid alert id")?;
                    let response = http
                        .post(&url)
                        .header("Idempotency-Key", id)
                        .json(v)
                        .send()?;
                    if !response.status().is_success() {
                        return Err("alert refused".into());
                    }
                    Ok(())
                });
                if result.is_err() {
                    eprintln!("Alert handoff pending, retrying in {delay}s");
                    thread::sleep(Duration::from_secs(delay));
                    delay = (delay * 2).min(60);
                    if matches!(
                        rx.try_recv(),
                        Err(std::sync::mpsc::TryRecvError::Disconnected)
                    ) {
                        break;
                    }
                } else {
                    delay = 1;
                    if rx.recv().is_err() {
                        break;
                    }
                }
            }
        });
        log.trim(
            1 << 30,
            30 * 86400,
            log.reader().offset("inbox")?.saturating_sub(1),
        )?;
        Ok(Some(Self {
            log,
            source,
            recipient,
            delay: cfg["alertSeconds"].as_i64().unwrap_or(120),
            sent,
            notify: tx,
        }))
    }
    pub fn observe(&mut self, board: &Value) -> ResultHD<()> {
        let now = now();
        for row in board["sessions"].as_array().into_iter().flatten() {
            let (Some(id), Some(state), Some(since), Some(at)) = (
                row["ID"].as_str(),
                row["State"].as_str(),
                row["Since"].as_i64(),
                row["At"].as_i64(),
            ) else {
                continue;
            };
            if !important(state)
                || since <= 0
                || since > now
                || now - since < self.delay
                || now.abs_diff(at) > 30
                || self.sent.get(id) == Some(&since)
            {
                continue;
            }
            let data = event(&self.source, self.log.next(), &self.recipient, row);
            self.log.append(&[data])?;
            self.sent.insert(id.to_owned(), since);
            let _ = self.notify.try_send(());
        }
        Ok(())
    }
}
#[test]
fn crash_after_accept() {
    let dir = env::temp_dir().join(format!("ac.zeo.harnessdoctor.alert-{}", std::process::id()));
    let open = || {
        Log::segmented(&dir, &["seat-alerts".into()])
            .unwrap()
            .remove("seat-alerts")
            .unwrap()
    };
    let row = json!({"ID":"lab:a","Since":21,"State":"waiting-for-approval"});
    let mut l = open();
    let e = event("lab", 0, "ops", &row);
    assert_ne!(e["id"], event("lab", 0, "other", &row)["id"]);
    l.append(&[e]).unwrap();
    let mut accepted = vec![];
    assert!(dispatch(&l.reader(), |v| {
        accepted.push(v.clone());
        Err("lost acknowledgement".into())
    })
    .is_err());
    assert_eq!(l.reader().offset("inbox").unwrap(), 0);
    drop(l);
    let l = open();
    dispatch(&l.reader(), |v| {
        accepted.push(v.clone());
        Ok(())
    })
    .unwrap();
    assert_eq!(accepted[0], accepted[1]);
    assert_eq!(l.reader().offset("inbox").unwrap(), 1);
    drop(l);
    let l = open();
    dispatch(&l.reader(), |_| panic!("replayed accepted alert")).unwrap();
    drop(l);
    fs::remove_dir_all(dir).unwrap();
}
