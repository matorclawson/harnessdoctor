//! OpenPassword public client. Endpoints and the one authorized subject are operator-pinned.
use super::*;
use base64::{engine::general_purpose::URL_SAFE_NO_PAD as B64, Engine};
use ring::signature::{RsaPublicKeyComponents, RSA_PKCS1_2048_8192_SHA256};
use sha2::{Digest, Sha256};
use std::collections::BTreeMap;

struct Flow {
    expires: i64,
    verifier: String,
    nonce: String,
}
pub struct Provider {
    settings: Value,
    flows: Mutex<BTreeMap<String, Flow>>,
    http: reqwest::Client,
}
fn random() -> String {
    let mut b = [0; 32];
    getrandom::fill(&mut b).expect("system random");
    B64.encode(b)
}
fn endpoint(v: &Value) -> ResultHD<url::Url> {
    let u = url::Url::parse(v.as_str().ok_or("invalid OIDC endpoint")?)?;
    if u.origin().ascii_serialization() != "https://pass.zeo.ac"
        || !u.username().is_empty()
        || u.password().is_some()
        || u.fragment().is_some()
        || u.query().is_some()
    {
        return Err("invalid OpenPassword origin".into());
    }
    Ok(u)
}
impl Provider {
    pub fn binding(&self) -> Value {
        let s = &self.settings;
        json!([s["issuer"], s["subject"], s["client_id"], s["redirect_uri"]])
    }
    pub fn load(path: &str, host: &str) -> ResultHD<Self> {
        let settings: Value = serde_json::from_slice(&fs::read(path)?)?;
        for k in [
            "issuer",
            "authorization_endpoint",
            "token_endpoint",
            "jwks_uri",
            "reset",
        ] {
            endpoint(&settings[k])?;
        }
        for k in ["client_id", "subject"] {
            if settings[k].as_str().is_none_or(str::is_empty) {
                return Err("missing OIDC binding".into());
            }
        }
        if settings["redirect_uri"] != format!("https://{host}/login/callback") {
            return Err("invalid OIDC redirect".into());
        }
        Ok(Self {
            settings,
            flows: Default::default(),
            http: reqwest::Client::builder()
                .no_proxy()
                .redirect(reqwest::redirect::Policy::none())
                .timeout(Duration::from_secs(10))
                .build()?,
        })
    }
    pub fn reset(&self) -> &str {
        self.settings["reset"].as_str().unwrap()
    }
    pub fn start(&self) -> Option<(String, String)> {
        let mut flows = self.flows.lock().ok()?;
        flows.retain(|_, f| f.expires > now());
        if flows.len() >= 128 {
            return None;
        }
        let state = random();
        let nonce = random();
        let verifier = random();
        let mut u = endpoint(&self.settings["authorization_endpoint"]).ok()?;
        u.query_pairs_mut().extend_pairs([
            ("response_type", "code"),
            ("client_id", self.settings["client_id"].as_str()?),
            ("redirect_uri", self.settings["redirect_uri"].as_str()?),
            ("scope", "openid"),
            ("state", &state),
            ("nonce", &nonce),
            ("code_challenge_method", "S256"),
            (
                "code_challenge",
                &B64.encode(Sha256::digest(verifier.as_bytes())),
            ),
        ]);
        flows.insert(
            state.clone(),
            Flow {
                expires: now() + 300,
                verifier,
                nonce,
            },
        );
        Some((u.into(), state))
    }
    async fn json(response: reqwest::Response) -> Option<Value> {
        let mut r = response.error_for_status().ok()?;
        let mut data = vec![];
        while let Some(chunk) = r.chunk().await.ok()? {
            if data.len() + chunk.len() > 262144 {
                return None;
            }
            data.extend_from_slice(&chunk)
        }
        serde_json::from_slice(&data).ok()
    }
    pub async fn finish(&self, state: &str, code: &str) -> Option<i64> {
        let f = self.flows.lock().ok()?.remove(state)?;
        if f.expires <= now() || code.len() > 4096 {
            return None;
        }
        let c = &self.settings;
        let token = Self::json(
            self.http
                .post(c["token_endpoint"].as_str()?)
                .form(&[
                    ("grant_type", "authorization_code"),
                    ("client_id", c["client_id"].as_str()?),
                    ("redirect_uri", c["redirect_uri"].as_str()?),
                    ("code", code),
                    ("code_verifier", &f.verifier),
                ])
                .send()
                .await
                .ok()?,
        )
        .await?;
        let raw = token["id_token"].as_str()?;
        let (signed, signature) = raw.rsplit_once('.')?;
        let (header, body) = signed.split_once('.')?;
        let h: Value = serde_json::from_slice(&B64.decode(header).ok()?).ok()?;
        if h["alg"] != "RS256" || h["crit"] != Value::Null {
            return None;
        }
        let kid = h["kid"].as_str()?;
        let keys = Self::json(self.http.get(c["jwks_uri"].as_str()?).send().await.ok()?).await?;
        let k = keys["keys"].as_array()?.iter().find(|k| {
            k["kid"] == kid
                && k["kty"] == "RSA"
                && (k["use"].is_null() || k["use"] == "sig")
                && (k["alg"].is_null() || k["alg"] == "RS256")
        })?;
        RsaPublicKeyComponents {
            n: B64.decode(k["n"].as_str()?).ok()?,
            e: B64.decode(k["e"].as_str()?).ok()?,
        }
        .verify(
            &RSA_PKCS1_2048_8192_SHA256,
            signed.as_bytes(),
            &B64.decode(signature).ok()?,
        )
        .ok()?;
        let v: Value = serde_json::from_slice(&B64.decode(body).ok()?).ok()?;
        let t = now();
        if v["iss"] != c["issuer"]
            || v["aud"] != c["client_id"]
            || v["sub"] != c["subject"]
            || v["nonce"] != f.nonce
            || v["exp"].as_i64()? <= t
            || v["iat"].as_i64()?.abs_diff(t) > 330
            || v["nbf"].as_i64().is_some_and(|n| n > t)
            || (!v["azp"].is_null() && v["azp"] != c["client_id"])
        {
            return None;
        }
        Some(v["exp"].as_i64()?.min(t + 300))
    }
}
