//! Owner-only, volatile activity. Never send text through the durable observation channel.
use super::*;
use harnessdoctor_census::activity::{activity_line, latest_activity};
use std::os::unix::fs::{MetadataExt, OpenOptionsExt};
const PATH: &str = "/api/collector/activity";
fn grant_message(sig: &str, grant: &str) -> String {
    format!("ac.zeo.harnessdoctor.activity.v1\n{sig}\n{grant}")
}
#[derive(Default)]
pub(super) struct Sharing {
    grant: String,
    held: BTreeMap<String, (i64, BTreeMap<String, String>)>,
}
impl Sharing {
    pub(super) fn forget(&mut self, key: &VerifyingKey, id: Option<&str>) {
        let key = hex(key.as_bytes());
        if let Some(id) = id {
            if let Some((_, lines)) = self.held.get_mut(&key) {
                lines.remove(id);
            }
        } else {
            self.held.remove(&key);
        }
    }
    pub(super) fn expire(&mut self) {
        let cutoff = now() - 120;
        self.held.retain(|_, (at, _)| *at > cutoff);
    }
    fn toggle(&mut self, on: bool) {
        self.held.clear();
        self.grant = if on {
            pairing::random(32)
        } else {
            String::new()
        };
    }
    fn receive(
        &mut self,
        peer: &Peer,
        body: &[u8],
        sig: &str,
        sk: &SigningKey,
    ) -> Result<Value, u16> {
        if body.len() > 524288 {
            return Err(413);
        }
        let v: Value = serde_json::from_slice(body).map_err(|_| 400u16)?;
        let lines = v["lines"]
            .as_object()
            .filter(|m| m.len() <= 1024)
            .ok_or(400u16)?;
        if v.get("grant").is_some() {
            if self.grant.is_empty() || v["grant"] != self.grant {
                return Err(403);
            }
            let mut clean = BTreeMap::new();
            for (id, line) in lines {
                let line = line.as_str().filter(|l| l.len() <= 512).ok_or(400u16)?;
                if peer.state.rows.contains_key(id) && !line.contains('@') {
                    let text = activity_line(line);
                    if !text.is_empty() {
                        clean.insert(id.clone(), text);
                    }
                }
            }
            self.held
                .insert(hex(peer.public.as_bytes()), (now(), clean));
        } else if !lines.is_empty() {
            return Err(400);
        }
        let proof = sk.sign(grant_message(sig, &self.grant).as_bytes());
        Ok(json!({"grant":self.grant,"proof":STANDARD.encode(proof.to_bytes())}))
    }
}
impl Fleet {
    pub fn toggle_activity(&self, on: bool) {
        self.sharing.lock().unwrap().toggle(on)
    }
    pub fn activity(&self) -> Value {
        let peers = self.snapshot();
        let mut sharing = self.sharing.lock().unwrap();
        sharing.held.retain(|_, (at, _)| *at > now() - 120);
        let mut lines = BTreeMap::new();
        let held = sharing.held.clone();
        let on = !sharing.grant.is_empty();
        drop(sharing);
        for (host, dev) in peers.iter() {
            let p = dev.inner.lock().unwrap();
            if p.reader || p.revoked || p.seen < now() - 15 {
                continue;
            }
            if let Some((_, held)) = held.get(&hex(p.public.as_bytes())) {
                for (id, line) in held {
                    if p.state.rows.contains_key(id) {
                        lines.insert(format!("{host}:{id}"), line);
                    }
                }
            }
        }
        json!({"on":on,"lines":lines})
    }
    pub(super) fn accept_activity(&self, p: &Peer, body: &[u8], sig: &str) -> Result<Value, u16> {
        self.sharing
            .lock()
            .unwrap()
            .receive(p, body, sig, &self.private)
    }
}
#[derive(Default)]
pub(super) struct Worker {
    next: i64,
    job: Option<thread::JoinHandle<()>>,
}
impl Sender {
    pub fn activity(&mut self, cfg: &Value, profile: &Value) {
        if cfg["shareActivity"] != true
            || now() < self.worker.next
            || self.worker.job.as_ref().is_some_and(|j| !j.is_finished())
        {
            return;
        }
        self.worker.next = now() + 15;
        let targets = cfg["sessions"]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(|s| {
                Some((
                    s["id"].as_str()?.to_owned(),
                    s["cli"].as_str()?.to_owned(),
                    s["log"].as_str()?.to_owned(),
                ))
            })
            .take(1024)
            .collect::<Vec<_>>();
        let profile = profile.clone();
        let (http, url) = self.activity_endpoint.clone();
        self.worker.job = Some(thread::spawn(move || {
            let _ = send(http, url, profile, targets);
        }));
    }
}
fn send(
    http: reqwest::blocking::Client,
    url: String,
    profile: Value,
    targets: Vec<(String, String, String)>,
) -> ResultHD<()> {
    let sk = key(&profile)?;
    let server = VerifyingKey::from_bytes(&decode(profile["serverKey"].as_str().ok_or("no key")?)?)
        .map_err(|_| "bad public key")?;
    let id = hex(sk.verifying_key().as_bytes());
    let post = |v: Value| -> ResultHD<String> {
        let body = serde_json::to_vec(&v)?;
        let stamp = now().to_string();
        let nonce = pairing::random(16);
        let sig = STANDARD.encode(
            sk.sign(message(&id, PATH, &stamp, &nonce, &body).as_bytes())
                .to_bytes(),
        );
        let r = http
            .post(&url)
            .header("HD-Device", &id)
            .header("HD-Time", stamp)
            .header("HD-Nonce", nonce)
            .header("HD-Signature", &sig)
            .body(body)
            .send()?
            .error_for_status()?;
        let response: Value = serde_json::from_reader(r.take(4096))?;
        let grant = response["grant"].as_str().ok_or("empty response")?;
        let proof = STANDARD.decode(response["proof"].as_str().ok_or("missing proof")?)?;
        server
            .verify_strict(
                grant_message(&sig, grant).as_bytes(),
                &Signature::from_slice(&proof).map_err(|_| "bad proof")?,
            )
            .map_err(|_| "invalid grant")?;
        Ok(grant.to_owned())
    };
    let grant = post(json!({"lines":{}}))?;
    if grant.is_empty() {
        return Ok(());
    }
    let mut lines = BTreeMap::new();
    let start = Instant::now();
    for (id, cli, path) in targets {
        if start.elapsed() > Duration::from_secs(4) {
            break;
        }
        let Ok(mut f) = fs::OpenOptions::new()
            .read(true)
            .custom_flags(
                (rustix::fs::OFlags::NOFOLLOW | rustix::fs::OFlags::NONBLOCK).bits() as i32,
            )
            .open(path)
        else {
            continue;
        };
        if !f
            .metadata()
            .is_ok_and(|m| m.is_file() && m.uid() == rustix::process::geteuid().as_raw())
        {
            continue;
        }
        let text = latest_activity(&mut f, &cli);
        if !text.is_empty() && !text.contains('@') {
            lines.insert(id, text);
        }
    }
    post(json!({"grant":grant,"lines":lines}))?;
    Ok(())
}
