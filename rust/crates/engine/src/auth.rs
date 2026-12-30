use super::*;
use argon2::{Algorithm, Argon2, Params, Version};
use axum::http::HeaderMap;
use base64::{engine::general_purpose::STANDARD, Engine};
use std::collections::{BTreeMap, VecDeque};
use subtle::ConstantTimeEq;

fn random() -> String {
    let mut b = [0; 32];
    getrandom::fill(&mut b).expect("OS random");
    b.iter().map(|v| format!("{v:02x}")).collect()
}
fn hash(pass: &str, salt: &[u8]) -> [u8; 32] {
    let mut out = [0; 32];
    Argon2::new(
        Algorithm::Argon2id,
        Version::V0x13,
        Params::new(65536, 3, 4, Some(32)).unwrap(),
    )
    .hash_password_into(pass.as_bytes(), salt, &mut out)
    .unwrap();
    out
}
fn credential(user: &str, pass: &str) -> Value {
    let salt = random();
    let result = hash(pass, salt.as_bytes());
    json!({"User":user,"Salt":STANDARD.encode(salt),"Hash":STANDARD.encode(result),"Kdf":"argon2id-v19-m65536-t3-p4"})
}
fn verify(v: &Value, pass: &str) -> bool {
    let (Ok(salt), Ok(expected)) = (
        STANDARD.decode(v["Salt"].as_str().unwrap_or("")),
        STANDARD.decode(v["Hash"].as_str().unwrap_or("")),
    ) else {
        return false;
    };
    if !(8..=1024).contains(&salt.len()) || expected.len() != 32 {
        return false;
    }
    let mut computed = [0; 32];
    if v["Kdf"] == "argon2id-v19-m65536-t3-p4" {
        computed = hash(pass, &salt)
    } else if let Some(iter) = v["Iterations"]
        .as_u64()
        .filter(|n| (1..=6_000_000).contains(n))
    {
        pbkdf2::pbkdf2_hmac::<sha2::Sha256>(pass.as_bytes(), &salt, iter as u32, &mut computed);
    } else {
        return false;
    }
    bool::from(computed.ct_eq(expected.as_slice()))
}
pub(super) fn fingerprint(key: &str) -> String {
    use sha2::{Digest, Sha256};
    format!("{:x}", Sha256::digest(key))
}
pub struct Owner {
    path: Option<PathBuf>,
    _guard: Option<fs::File>,
    record: Value,
    code: Option<(String, i64)>,
    sessions: BTreeMap<String, i64>,
    attempts: VecDeque<(i64, std::net::IpAddr)>,
}
fn epoch_matches(record: &Value, password: &Value) -> bool {
    record["Claimed"].as_i64().unwrap_or(0) > 0
        && password["Epoch"].as_i64().unwrap_or(0) == record["PasswordEpoch"].as_i64().unwrap_or(0)
}
#[test]
fn sign_out_epoch_contract() {
    let cases: Vec<Value> = serde_json::from_str(include_str!(
        "../../../../contracts/v1/server/sign-out-record.json"
    ))
    .unwrap();
    for case in cases {
        let f = &case["record"];
        assert_eq!(epoch_matches(f, &case["password"]), case["usable"] == true);
        assert_eq!(
            f["PasswordEpoch"].as_i64().unwrap_or_default(),
            case["saved"]
        );
    }
}
impl Owner {
    pub fn open(path: Option<PathBuf>, legacy: Option<PathBuf>) -> ResultHD<Self> {
        let mut record = Value::Null;
        let mut code = None;
        let guard = path.as_deref().map(lock).transpose()?;
        if let Some(p) = &path {
            if p.try_exists()? {
                record = serde_json::from_slice(&fs::read(p)?)?;
                if record["Kdf"] != "argon2id-v19-m65536-t3-p4" || !record["User"].is_string() {
                    return Err(
                        "invalid owner file, use --legacy-owner for an authorized migration".into(),
                    );
                }
            } else if let Some(dir) = legacy {
                let f: Value = serde_json::from_slice(&fs::read(dir.join("collectors.json"))?)?;
                record = serde_json::from_slice(&fs::read(dir.join("owner-password.json"))?)?;
                let origin = record["SetBy"].as_str().ok_or("no password origin")?;
                let d = &f["Devices"][origin];
                if !epoch_matches(&f, &record)
                    || !(origin == "recovery key"
                        || (d["Owner"] == true && d["Status"] == "approved"))
                    || record["Iterations"] != 600000
                {
                    return Err("legacy owner grant missing, revoked or expired".into());
                }
            } else {
                let s = random();
                eprintln!("One-time setup code (expires in 10 minutes): {s}");
                code = Some((s, now() + 600));
            }
        } else if legacy.is_some() {
            return Err("provide --owner NEW_FILE for migration".into());
        }
        let sessions = if record["Sessions"].is_object() {
            serde_json::from_value(record["Sessions"].clone())?
        } else {
            BTreeMap::new()
        };
        Ok(Self {
            path,
            _guard: guard,
            record,
            code,
            sessions,
            attempts: VecDeque::new(),
        })
    }
    pub fn valid_digest(&self, key: &str) -> bool {
        self.enabled() && self.sessions.get(key).is_some_and(|t| *t > now())
    }
    pub fn enabled(&self) -> bool {
        self.path.is_some()
    }
    pub fn setup(&self) -> bool {
        self.code.is_some()
    }
    pub fn token(h: &HeaderMap) -> String {
        h.get("cookie")
            .and_then(|s| s.to_str().ok())
            .unwrap_or("")
            .split(';')
            .find_map(|v| v.trim().strip_prefix("hd_session="))
            .unwrap_or("")
            .into()
    }
    pub fn allows(&self, key: &str) -> bool {
        !self.enabled()
            || self
                .sessions
                .get(&fingerprint(key))
                .is_some_and(|t| *t > now())
    }
    pub fn info(&self) -> Value {
        json!({"owner":self.enabled(),"user":self.record["User"],"sessions":self.sessions.values().filter(|t|**t>now()).count(),"version":env!("CARGO_PKG_VERSION")})
    }
    pub fn bind_identity(&mut self, binding: Value) -> ResultHD<()> {
        if self.enabled() && !self.setup() && self.record["Identity"] != binding {
            self.sessions.clear();
            self.record["Identity"] = binding;
            self.save()
                .map_err(|_| "cannot reset stale owner sessions")?;
        }
        Ok(())
    }
    fn save(&mut self) -> Result<(), u16> {
        self.record["Sessions"] = json!(self.sessions);
        atomic(
            self.path.as_ref().ok_or(403u16)?,
            &serde_json::to_vec(&self.record).map_err(|_| 503u16)?,
        )
        .map_err(|_| 503u16)
    }
    pub fn issue(&mut self, expires: i64) -> Result<String, u16> {
        if self.record["Kdf"].is_null() {
            return Err(403);
        }
        self.sessions.retain(|_, t| *t > now());
        if self.sessions.len() >= 256 {
            return Err(429);
        }
        let id = random();
        self.sessions.insert(fingerprint(&id), expires);
        self.save()?;
        Ok(id)
    }
    pub fn change(
        &mut self,
        ip: std::net::IpAddr,
        action: &str,
        token: &str,
        body: &Value,
    ) -> Result<String, u16> {
        let Some(path) = &self.path else {
            return Err(403);
        };
        self.sessions.retain(|_, t| *t > now());
        if action == "logout" || action == "logout-all" {
            if !self.allows(token) {
                return Err(401);
            }
            if action == "logout-all" {
                self.sessions.clear()
            } else {
                self.sessions.remove(&fingerprint(token));
            }
            self.save()?;
            return Ok(String::new());
        }
        let user = body["user"].as_str().unwrap_or("").trim();
        let pass = body["password"].as_str().unwrap_or("");
        if pass.len() > 256 {
            return Err(400);
        }
        self.attempts.retain(|(t, _)| *t > now() - 3600);
        if self.attempts.len() >= 500
            || self
                .attempts
                .iter()
                .filter(|(t, _)| *t > now() - 60)
                .count()
                >= 60
            || self
                .attempts
                .iter()
                .filter(|(t, a)| *a == ip && *t > now() - 60)
                .count()
                >= 5
            || self.attempts.iter().filter(|(_, a)| *a == ip).count() >= 20
        {
            return Err(429);
        }
        self.attempts.push_back((now(), ip));
        let name = match action {
            "setup" => {
                let Some((ref code, expires)) = self.code else {
                    return Err(409);
                };
                if expires < now()
                    || !bool::from(
                        code.as_bytes()
                            .ct_eq(body["code"].as_str().unwrap_or("").as_bytes()),
                    )
                {
                    return Err(401);
                }
                user.to_owned()
            }
            "login" => {
                if !verify(&self.record, pass)
                    || !user.eq_ignore_ascii_case(self.record["User"].as_str().unwrap_or(""))
                {
                    return Err(401);
                }
                user.to_owned()
            }
            "password" => {
                if !self.allows(token)
                    || !verify(&self.record, body["current"].as_str().unwrap_or(""))
                {
                    return Err(401);
                }
                self.record["User"].as_str().unwrap_or("").to_owned()
            }
            _ => return Err(404),
        };
        if action != "login" || self.record["Iterations"].is_number() {
            if name.is_empty() || name.len() > 80 || pass.chars().count() < 12 {
                return Err(400);
            }
            let new = credential(&name, pass);
            atomic(path, new.to_string().as_bytes()).map_err(|_| 503u16)?;
            self.record = new;
            self.code = None;
            self.sessions.clear()
        }
        self.attempts.pop_back();
        self.issue(now() + 43200)
    }
}
