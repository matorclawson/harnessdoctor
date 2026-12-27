//! A release's `MANIFEST.json` and the files it names:
//! `contracts/v1/server/release-manifest.json`. **This checks no signature**, so
//! nothing read here may be trusted yet, and nothing installs by it.

// The same sources the census and hd-watch build.
#[allow(dead_code)]
#[path = "../../census/src/json.rs"]
mod json;
#[path = "../../hd-watch/src/sha256.rs"]
mod sha256;

use json::Read;

/// The platforms of a release, and what each one's file name ends in.
const PLATFORMS: [(&str, &str); 4] = [
    ("server", ".zip"),
    ("collector-linux-amd64", "-collector-linux-amd64"),
    ("collector-linux-arm64", "-collector-linux-arm64"),
    ("collector-darwin-arm64", "-collector-darwin-arm64"),
];

#[derive(Debug, PartialEq)]
pub struct Artifact {
    pub platform: &'static str,
    pub file: String,
    pub sha256: String,
}

#[derive(Debug, PartialEq)]
pub struct Manifest {
    pub version: String,
    pub commit: String,
    pub released_at: String,
    /// One for each platform, in the order above.
    pub artifacts: Vec<Artifact>,
}

/// The values of an object that has exactly these names, each once.
fn exactly<'a, const N: usize>(value: &'a Read, names: [&str; N]) -> Option<[&'a Read; N]> {
    let Read::Object(members) = value else {
        return None;
    };
    if members.len() != N {
        return None;
    }
    let found = names.map(|name| members.iter().find(|m| m.0 == name).map(|m| &m.1));
    found
        .iter()
        .all(Option::is_some)
        .then(|| found.map(|v| v.unwrap_or(&Read::Null)))
}

fn text(value: &Read) -> Option<&str> {
    match value {
        Read::Text(t) => Some(t),
        _ => None,
    }
}

fn hex(value: &str, length: usize) -> bool {
    value.len() == length
        && value
            .bytes()
            .all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
}

fn number(part: &str) -> bool {
    !part.is_empty()
        && part.bytes().all(|b| b.is_ascii_digit())
        && (part == "0" || !part.starts_with('0'))
}

/// Whether `time` is `YYYY-MM-DDTHH:MM:SS`, a fraction or none, and `Z`.
fn utc(time: &str) -> bool {
    let Some(time) = time.strip_suffix('Z') else {
        return false;
    };
    let (whole, fraction) = match time.split_once('.') {
        Some((whole, fraction)) => (whole, Some(fraction)),
        None => (time, None),
    };
    let shape = b"0000-00-00T00:00:00";
    whole.len() == shape.len()
        && whole.bytes().zip(shape).all(|(b, &s)| match s {
            b'0' => b.is_ascii_digit(),
            s => b == s,
        })
        && fraction.is_none_or(|f| !f.is_empty() && f.bytes().all(|b| b.is_ascii_digit()))
}

/// The manifest in `source`, or none for anything but exactly version 1 of it
/// for this product.
pub fn read(source: &[u8]) -> Option<Manifest> {
    let value = json::decode(source).ok()?;
    let [schema, product, version, commit, released_at, artifacts] = exactly(
        &value,
        [
            "schema",
            "product",
            "version",
            "commit",
            "released_at",
            "artifacts",
        ],
    )?;
    if text(schema)? != "zeo.release-manifest/v1" || text(product)? != "harnessdoctor" {
        return None;
    }
    let (version, commit, released_at) = (text(version)?, text(commit)?, text(released_at)?);
    let parts: Vec<&str> = version.split('.').collect();
    if parts.len() != 3 || !parts.into_iter().all(number) || !hex(commit, 40) || !utc(released_at) {
        return None;
    }
    let entries = exactly(artifacts, PLATFORMS.map(|p| p.0))?;
    let artifacts = PLATFORMS
        .iter()
        .zip(entries)
        .map(|(&(platform, ending), entry)| {
            let [file, sha256, sig_file] = exactly(entry, ["file", "sha256", "sig_file"])?;
            let (file, sha256) = (text(file)?, text(sha256)?);
            let named = format!("harnessdoctor-{version}{ending}");
            let signed = text(sig_file)? == format!("{named}.sig");
            (file == named && signed && hex(sha256, 64)).then(|| Artifact {
                platform,
                file: named,
                sha256: sha256.into(),
            })
        })
        .collect::<Option<_>>()?;
    Some(Manifest {
        version: version.into(),
        commit: commit.into(),
        released_at: released_at.into(),
        artifacts,
    })
}

/// Whether `content` is the file the artifact names.
pub fn is(artifact: &Artifact, content: &[u8]) -> bool {
    sha256::hex(content) == artifact.sha256
}
