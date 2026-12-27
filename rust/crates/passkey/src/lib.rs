//! The checks of a passkey answer (WebAuthn) that need no key:
//! `contracts/v1/server/passkey.json`. **This checks no signature**, so passing
//! it signs nobody in.

// The same sources the census and hd-watch build.
#[allow(dead_code)]
#[path = "../../census/src/json.rs"]
mod json;
#[path = "../../hd-watch/src/sha256.rs"]
mod sha256;

use json::Read;

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Kind {
    Registration,
    Assertion,
}

/// How long a challenge can be answered, in seconds.
const LIFE: i64 = 300;
/// How many can wait for an answer; the oldest goes first.
const WAITING: usize = 64;

/// The challenges issued and not yet answered.
#[derive(Default)]
pub struct Challenges(Vec<(String, Kind, i64)>);

impl Challenges {
    /// Keeps `value`, which the caller made from a random source.
    pub fn issue(&mut self, value: &str, kind: Kind, now: i64) {
        self.0.retain(|c| c.0 != value && now - c.2 < LIFE);
        if self.0.len() == WAITING {
            self.0.remove(0);
        }
        self.0.push((value.into(), kind, now));
    }

    /// Whether `value` was waiting for this answer. It waits no more either way.
    pub fn take(&mut self, value: &str, kind: Kind, now: i64) -> bool {
        let Some(at) = self.0.iter().position(|c| c.0 == value) else {
            return false;
        };
        let (_, issued_for, issued) = self.0.remove(at);
        issued_for == kind && (0..LIFE).contains(&(now - issued))
    }
}

/// Whether the browser's `clientDataJSON` answers `challenge` for `kind` from
/// one of `origins`, and was not made in a frame of another page. A browser may
/// add members of its own; none may be given twice.
pub fn client_data(source: &[u8], kind: Kind, challenge: &str, origins: &[&str]) -> bool {
    let Ok(Read::Object(members)) = json::decode(source) else {
        return false;
    };
    let mut names: Vec<&str> = members.iter().map(|m| m.0.as_str()).collect();
    names.sort_unstable();
    if names.windows(2).any(|pair| pair[0] == pair[1]) {
        return false;
    }
    let member = |name: &str| members.iter().find(|m| m.0 == name).map(|m| &m.1);
    let text = |name: &str| match member(name) {
        Some(Read::Text(t)) => Some(t.as_str()),
        _ => None,
    };
    let wanted = match kind {
        Kind::Registration => "webauthn.create",
        Kind::Assertion => "webauthn.get",
    };
    let framed = member("topOrigin").is_some()
        || !matches!(member("crossOrigin"), None | Some(Read::Bool(false)));
    text("type") == Some(wanted)
        && text("challenge") == Some(challenge)
        && text("origin").is_some_and(|o| origins.contains(&o))
        && !framed
}

const PRESENT: u8 = 0x01;
const VERIFIED: u8 = 0x04;
const BACKUP_ELIGIBLE: u8 = 0x08;
const BACKED_UP: u8 = 0x10;
const CREDENTIAL: u8 = 0x40;
const EXTENSIONS: u8 = 0x80;

/// The signature counter to keep from `data`, the authenticator data of an
/// answer for the site `rp_id`, or none when it is refused. `stored` is the
/// counter kept for the credential, 0 at registration. The credential and its
/// key are not read here.
pub fn authenticator(data: &[u8], kind: Kind, rp_id: &str, stored: u32) -> Option<u32> {
    let (site, rest) = data.split_at_checked(32)?;
    let (&flags, rest) = rest.split_first()?;
    let (count, rest) = rest.split_at_checked(4)?;
    let count = u32::from_be_bytes(count.try_into().ok()?);
    let hashed: String = site.iter().map(|b| format!("{b:02x}")).collect();
    let set = |flag: u8| flags & flag != 0;
    if hashed != sha256::hex(rp_id.as_bytes())
        || !set(PRESENT)
        || !set(VERIFIED)
        || set(BACKED_UP) && !set(BACKUP_ELIGIBLE)
        || set(CREDENTIAL) != (kind == Kind::Registration)
        // An authenticator that counts must count up; a copy of it would not.
        || (stored != 0 || count != 0) && count <= stored
    {
        return None;
    }
    let after = match kind {
        Kind::Assertion => rest,
        Kind::Registration => {
            // 16 bytes of model, the length of the credential id, the id, and
            // then its public key, which is not empty.
            let (length, rest) = rest.get(16..)?.split_at_checked(2)?;
            let length = usize::from(u16::from_be_bytes(length.try_into().ok()?));
            rest.get(length..).filter(|key| !key.is_empty())?;
            return (length > 0).then_some(count);
        }
    };
    (after.is_empty() != set(EXTENSIONS)).then_some(count)
}
