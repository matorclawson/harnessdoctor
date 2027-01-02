//! Two-code enrollment. The server stores only public keys. No inbound challenge grants owner access.
use super::*;
use std::collections::VecDeque;
use subtle::ConstantTimeEq;
struct Pending {
    id: String,
    reader: bool,
    public: VerifyingKey,
    code: String,
    answer: Option<(String, String)>,
    expires: i64,
    tries: u8,
}
#[derive(Default)]
pub(super) struct Registry {
    completed: BTreeMap<String, (i64, String, Value)>,
    pending: BTreeMap<String, Pending>,
    recent: VecDeque<i64>,
    approved: Vec<Value>,
    slots: BTreeMap<String, Log>,
    segmented: bool,
}
pub(super) fn random(n: usize) -> String {
    let mut buf = vec![0; n];
    getrandom::fill(&mut buf).expect("system random");
    hex(&buf)
}
fn available<'a>(
    existing: impl Iterator<Item = &'a VerifyingKey>,
    candidate: &VerifyingKey,
) -> bool {
    !candidate.is_weak() && !existing.into_iter().any(|k| k == candidate)
}
fn valid(id: &str) -> bool {
    !id.is_empty()
        && id.len() < 64
        && id
            .bytes()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, b'_' | b'-'))
}
impl Registry {
    pub(super) fn load(
        folder: &Path,
        stores: &mut BTreeMap<String, Log>,
        peers: &mut Devices,
    ) -> ResultHD<Self> {
        let path = folder.join("paired.json");
        let approved: Vec<Value> = if path.try_exists()? {
            serde_json::from_slice(&fs::read(path)?)?
        } else {
            vec![]
        };
        let slots = stores
            .extract_if(.., |key, _| key.starts_with("enrolled-"))
            .collect::<BTreeMap<_, _>>();
        let mut reg = Self {
            segmented: stores.contains_key("seat-alerts") || !slots.is_empty(),
            slots,
            ..Default::default()
        };
        for entry in approved {
            reg.insert(folder, peers, entry, false)?
        }
        if reg.slots.values().any(|log| log.next() != 0) {
            return Err("orphaned enrollment store".into());
        }
        Ok(reg)
    }
    fn insert(
        &mut self,
        folder: &Path,
        peers: &mut Devices,
        entry: Value,
        persist: bool,
    ) -> ResultHD<()> {
        let id = entry["id"].as_str().ok_or("invalid enrolled id")?;
        let pk = entry["public"].as_str().ok_or("invalid enrolled key")?;
        let reader = entry["reader"].as_bool().ok_or("invalid role")?;
        let public = VerifyingKey::from_bytes(&decode(pk)?).map_err(|_| "invalid public key")?;
        if !valid(id)
            || peers.contains_key(id)
            || !available(peers.values().map(|p| &p.public), &public)
        {
            return Err("duplicate id or key".into());
        }
        let slot = format!("enrolled-{}", self.approved.len());
        let mut saved = 0;
        let mut state = Projection::default();
        let nonces = nonces::Window::open(folder, pk)?;
        let revoked = folder.join(format!("{pk}.revoked")).try_exists()?;
        if persist && revoked {
            return Err("revoked key".into());
        }
        let external = folder.join(pk);
        let mut regular = None;
        if entry["store"] == "key-v1" {
            if !self.segmented || !entry["slot"].is_null() {
                return Err("enrollment format mismatch".into());
            }
            if !reader && !revoked {
                let path = folder.join("devices").join(pk);
                if !persist && !path.join("journal.v1").try_exists()? {
                    return Err("missing device receipt store".into());
                }
                let log = Log::segmented(&path, &["device-receipts".to_owned()])?
                    .remove("device-receipts")
                    .unwrap();
                if persist && log.next() != 0 {
                    return Err("orphaned device receipts".into());
                }
                saved = restore(folder, public.as_bytes(), &log, &mut state)?;
                regular = Some(log);
            }
        } else if self.segmented {
            let log = self.slots.get(&slot).ok_or("enrollment capacity")?;
            if entry["slot"] != slot || external.try_exists()? || persist && log.next() != 0 {
                return Err("invalid enrollment slot".into());
            }
            saved = restore(folder, public.as_bytes(), log, &mut state)?;
        } else {
            if !entry["slot"].is_null() || persist && external.try_exists()? {
                return Err("invalid enrollment store".into());
            }
            regular = Some(Log::open(&external, "received", |_, v| {
                state.apply(&v, false);
                Ok(())
            })?);
        }
        if persist {
            let mut next = self.approved.clone();
            for stored in &mut next {
                if stored["completion"]["expires"]
                    .as_i64()
                    .is_some_and(|expires| expires <= now())
                {
                    stored.as_object_mut().unwrap().remove("completion");
                }
            }
            next.push(entry.clone());
            atomic(&folder.join("paired.json"), &serde_json::to_vec(&next)?)?;
        }
        let log = if entry["store"] == "key-v1" {
            regular
        } else {
            regular.or_else(|| self.slots.remove(&slot))
        };
        peers.insert(
            id.to_owned(),
            Device::new(Peer {
                public,
                reader,
                revoked,
                seen: 0,
                log,
                state,
                saved,
                nonces,
            }),
        );
        let done = &entry["completion"];
        if let Some(expires) = done["expires"].as_i64().filter(|t| *t > now()) {
            self.completed.insert(
                done["request"].as_str().ok_or("bad request")?.into(),
                (
                    expires,
                    done["digest"].as_str().ok_or("bad digest")?.into(),
                    done["reply"].clone(),
                ),
            );
        }
        self.approved.push(entry);
        Ok(())
    }
}
impl Fleet {
    pub fn handshake(
        &self,
        stage: &str,
        body: &Value,
        auth: &auth::Owner,
        session: &str,
    ) -> Result<Value, u16> {
        if !auth.enabled() || auth.setup() {
            return Err(403);
        }
        let mut reg = self.registry.lock().unwrap();
        let mut peers = self.peers.lock().unwrap();
        let t = now();
        reg.pending.retain(|_, p| p.expires > t);
        if stage == "start" {
            reg.recent.retain(|at| *at > t - 60);
            if reg.recent.len() >= 30 || reg.pending.len() >= 64 {
                return Err(429);
            }
            reg.recent.push_back(t);
            let id = body["id"].as_str().filter(|s| valid(s)).ok_or(400u16)?;
            let reader = match body["role"].as_str() {
                Some("reader") => true,
                Some("collector") => false,
                _ => return Err(400),
            };
            let key = decode(body["public"].as_str().ok_or(400u16)?).map_err(|_| 400u16)?;
            let public = VerifyingKey::from_bytes(&key).map_err(|_| 400u16)?;
            if peers.contains_key(id)
                || !available(peers.values().map(|p| &p.public), &public)
                || reg
                    .pending
                    .values()
                    .any(|p| p.public == public || p.id == id)
            {
                return Err(409);
            }

            let request = random(32);
            let code = random(6);
            reg.pending.insert(
                request.clone(),
                Pending {
                    id: id.into(),
                    reader,
                    public,
                    code: code.clone(),
                    answer: None,
                    expires: t + 300,
                    tries: 0,
                },
            );
            return Ok(json!({"request":request,"code":code,"expires":t+300}));
        }
        if matches!(stage, "pair-review" | "pair-approve") {
            if !auth.allows(session) {
                return Err(403);
            }
            let a = body["code"].as_str().ok_or(400u16)?;
            let p = reg
                .pending
                .values_mut()
                .find(|p| p.code == a && p.answer.is_none())
                .ok_or(404u16)?;
            let pk = hex(p.public.as_bytes());
            if stage == "pair-review" {
                return Ok(
                    json!({"id":p.id,"role":if p.reader{"reader"}else{"collector"},"public":pk,"expires":p.expires}),
                );
            }
            if body["public"] != pk {
                return Err(409);
            }
            let b = random(6);
            p.answer = Some((b.clone(), auth::fingerprint(session)));
            return Ok(json!({"code":b,"expires":p.expires}));
        }
        if stage != "finish" {
            return Err(404);
        }
        let request = body["request"].as_str().ok_or(400u16)?;
        reg.completed.retain(|_, (expires, _, _)| *expires > t);
        // The commitment binds both the response code and the already verified signature.
        let digest = hex(&Sha256::digest(
            serde_json::to_vec(&json!([request, body["code"], body["proof"]]))
                .map_err(|_| 400u16)?,
        ));
        if let Some((_, expected, reply)) = reg.completed.get(request) {
            if !bool::from(expected.as_bytes().ct_eq(digest.as_bytes())) {
                return Err(403);
            }
            let dev = peers.get(reply["id"].as_str().unwrap()).ok_or(410u16)?;
            if dev.inner.lock().unwrap().revoked {
                return Err(403);
            }
            return Ok(reply.clone());
        }
        let mut p = reg.pending.remove(request).ok_or(410u16)?;
        let Some((answer, owner)) = &p.answer else {
            reg.pending.insert(request.into(), p);
            return Err(409);
        };
        if !auth.valid_digest(owner) {
            return Err(403);
        }
        let signature = body["proof"]
            .as_str()
            .and_then(|s| STANDARD.decode(s).ok())
            .and_then(|b| Signature::from_slice(&b).ok());
        let input = format!("ac.zeo.harnessdoctor.pair.v1\n{request}\n{answer}");
        if !bool::from(
            answer
                .as_bytes()
                .ct_eq(body["code"].as_str().unwrap_or("").as_bytes()),
        ) || !signature.is_some_and(|sig| p.public.verify_strict(input.as_bytes(), &sig).is_ok())
        {
            p.tries += 1;
            if p.tries < 5 {
                reg.pending.insert(request.into(), p);
                return Err(422);
            }
            return Err(410);
        }
        let reply = json!({"id":p.id,"serverKey":hex(self.private.verifying_key().as_bytes()),"role":if p.reader{"reader"}else{"collector"}});
        let entry = json!({"id":p.id,"public":hex(p.public.as_bytes()),"reader":p.reader,"store":reg.segmented.then_some("key-v1"),"completion":{"expires":t+300,"request":request,"digest":digest,"reply":reply}});
        if reg.insert(&self.folder, &mut peers, entry, true).is_err() {
            reg.pending.insert(request.into(), p);
            return Err(503);
        }
        Ok(reply)
    }
}
pub fn command(role: &str, action: &str, args: &[String]) -> ResultHD<()> {
    let mut opts = BTreeMap::new();
    let mut chunks = args.chunks_exact(2);
    for pair in &mut chunks {
        if !["--profile", "--server", "--ca", "--id"].contains(&pair[0].as_str())
            || opts.insert(pair[0].as_str(), pair[1].as_str()).is_some()
        {
            return Err("invalid pairing option".into());
        }
    }
    if !chunks.remainder().is_empty() {
        return Err("missing option value".into());
    }
    let path = PathBuf::from(opts.get("--profile").ok_or("missing option --profile")?);
    let _guard = lock(&path)?;
    let mut profile = if action == "pair" {
        if path.try_exists()? {
            return Err("profile already exists".into());
        }
        let id = *opts
            .get("--id")
            .filter(|s| valid(s))
            .ok_or("invalid device id")?;
        let file = path.with_added_extension("key");
        let mut seed = [0; 32];
        getrandom::fill(&mut seed).map_err(|_| "random")?;
        if !file.try_exists()? {
            let mut keyfile = fs::OpenOptions::new()
                .create_new(true)
                .mode(0o600)
                .write(true)
                .open(&file)?;
            keyfile.write_all(&seed)?;
            keyfile.sync_all()?;
        }
        json!({"role":role,"id":id,"keyFile":env::current_dir()?.join(file),"origin":opts.get("--server").ok_or("missing option --server")?,"ca":opts.get("--ca").map(|s|Path::new(s).canonicalize()).transpose()?})
    } else {
        serde_json::from_slice(&fs::read(&path)?)?
    };
    if profile["role"] != role {
        return Err("profile role mismatch".into());
    }
    let u = url::Url::parse(profile["origin"].as_str().ok_or("invalid server")?)?;
    if u.path() != "/"
        || u.query().is_some()
        || u.fragment().is_some()
        || !u.username().is_empty()
        || u.password().is_some()
        || !(u.scheme() == "https" || u.scheme() == "http" && u.host_str() == Some("127.0.0.1"))
    {
        return Err("use HTTPS or loopback origin".into());
    }
    let mut builder = reqwest::blocking::Client::builder()
        .no_proxy()
        .redirect(reqwest::redirect::Policy::none())
        .timeout(Duration::from_secs(12));
    if let Some(ca) = profile["ca"].as_str() {
        builder = builder.add_root_certificate(reqwest::Certificate::from_pem(&fs::read(ca)?)?)
    }
    let http = builder.build()?;
    let sk = key(&profile)?;
    let public = hex(sk.verifying_key().as_bytes());
    let post = |stage: &str, data: Value| -> ResultHD<Value> {
        let r = http
            .post(u.join(&format!("/api/handshake/{stage}"))?)
            .json(&data)
            .send()?;
        if !r.status().is_success() {
            return Err(format!("enrollment {stage} refused ({})", r.status()).into());
        }
        Ok(serde_json::from_reader(r.take(65536))?)
    };
    if action == "pair" {
        let pending = path.with_added_extension("pending");
        let previous: Value = if pending.try_exists()? {
            serde_json::from_slice(&fs::read(&pending)?)?
        } else {
            Value::Null
        };
        let retry = previous["until"].as_i64().is_some_and(|t| t > now());
        let start = if retry {
            if previous["profile"] != profile || previous["public"] != public {
                return Err("different enrollment in progress".into());
            }
            json!({"request":previous["request"],"expires":previous["until"]})
        } else {
            post(
                "start",
                json!({"id":profile["id"],"role":role,"public":public}),
            )?
        };
        let request = start["request"].as_str().ok_or("invalid request")?;
        println!(
            "{}",
            json!({"stage":if retry{"retry"}else{"approval"},"id":profile["id"],"role":role,"public":public,"code":start["code"],"expires":start["expires"],"url":u.join("/devices/add")?.as_str(),"next":"Verify the device and key in the owner browser. Enter its response code on stdin."})
        );
        io::stdout().flush()?;
        let mut line = String::new();
        io::stdin().read_line(&mut line)?;
        let answer = line.trim();
        if !retry {
            atomic(
                &pending,
                &serde_json::to_vec(
                    &json!({"request":request,"until":now()+300,"profile":profile,"public":public}),
                )?,
            )?
        }
        let proof =
            sk.sign(format!("ac.zeo.harnessdoctor.pair.v1\n{request}\n{answer}").as_bytes());
        let data =
            json!({"request":request,"code":answer,"proof":STANDARD.encode(proof.to_bytes())});
        let mut tries = 0;
        let reply = loop {
            match post("finish", data.clone()) {
                Ok(reply) => break reply,
                Err(e)
                    if tries < 2 && e.downcast_ref::<reqwest::Error>().is_some()
                        || tries < 2 && e.downcast_ref::<serde_json::Error>().is_some() =>
                {
                    tries += 1;
                    thread::sleep(Duration::from_millis(200 * tries));
                }
                Err(e) => return Err(e),
            }
        };
        if reply["id"] != profile["id"] || reply["role"] != role {
            return Err("invalid enrollment answer".into());
        }
        decode(reply["serverKey"].as_str().ok_or("missing server key")?)?;
        profile["serverKey"] = reply["serverKey"].clone();
        if u.scheme() == "https" {
            profile["url"] = json!(u.as_str())
        } else {
            profile["port"] = json!(u.port_or_known_default())
        }
        if role == "collector" {
            profile["outbox"] = json!(path
                .canonicalize()
                .unwrap_or(env::current_dir()?.join(&path))
                .with_added_extension("outbox"))
        }
        atomic(&path, &serde_json::to_vec(&profile)?)?;
        let _ = fs::remove_file(&pending);
        println!(
            "{}",
            json!({"stage":"paired","profile":path,"id":profile["id"],"role":role})
        );
    } else {
        let endpoint = "/api/reader/board";
        let stamp = now().to_string();
        let nonce = random(16);
        let bytes = b"{}";
        let sig = sk.sign(message(&public, endpoint, &stamp, &nonce, bytes).as_bytes());
        let r = http
            .post(u.join(endpoint)?)
            .header("HD-Device", public)
            .header("HD-Time", stamp)
            .header("HD-Nonce", nonce)
            .header("HD-Signature", STANDARD.encode(sig.to_bytes()))
            .body(bytes.to_vec())
            .send()?
            .error_for_status()?;
        let result: Value = serde_json::from_reader(r.take(4 << 20))?;
        println!("{result}");
    }
    Ok(())
}
#[test]
fn role_key_uniqueness() {
    let f: Value =
        serde_json::from_str(include_str!("../../../../contracts/v1/server/reader.json")).unwrap();
    let k = SigningKey::from_bytes(&[2; 32]).verifying_key();
    for case in f["keys"].as_array().unwrap() {
        let records = BTreeMap::from([(case["first"].as_str().unwrap(), k)]);
        assert!(!available(records.values(), &k), "{}", case["second"]);
    }
}
