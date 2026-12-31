//! Verify signed bytes before interpreting a release. Host mutation is outside this crate.
//! The formats are those of the releases already published: a PEM public key, a
//! base64 `MANIFEST.json.sig` and `zeo.release-manifest/v1`, as
//! `scripts/write-manifest.sh` and `scripts/sign-release.sh` write them.
use super::*;
use base64::{engine::general_purpose::STANDARD, Engine};
use ed25519_dalek::{Signature, VerifyingKey};
use sha2::{Digest, Sha256};
use std::os::unix::fs::MetadataExt;
const TRUST: &str = "/etc/ac.zeo/trust/release-trust.pub";
/// The DER of an Ed25519 public key, before its 32 bytes.
const SPKI: [u8; 12] = [
    0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x03, 0x21, 0x00,
];
const UNAVAILABLE: &str = "release trust root unavailable. Have Nonlinear validate the approved fingerprint and provision /etc/ac.zeo/trust/release-trust.pub";
fn file(path: &Path, max: u64) -> ResultHD<fs::File> {
    let metadata = fs::symlink_metadata(path)?;
    if !metadata.is_file() || metadata.len() > max {
        return Err("invalid release file".into());
    }
    Ok(fs::File::open(path)?)
}
fn bytes(path: &Path, max: u64) -> ResultHD<Vec<u8>> {
    let mut b = vec![];
    file(path, max)?.take(max + 1).read_to_end(&mut b)?;
    if b.len() as u64 > max {
        return Err("invalid release size".into());
    }
    Ok(b)
}
/// The key's path through folders only root can change. Its folder must not be a
/// link; it is resolved once, every folder of that path is judged from the top
/// down, and the key is then read by that same path.
fn trusted(key: &Path) -> ResultHD<std::path::PathBuf> {
    let named = key.parent().ok_or("invalid trust path")?;
    let m = fs::symlink_metadata(named).map_err(|_| UNAVAILABLE)?;
    if !m.is_dir() {
        return Err("invalid trust folder".into());
    }
    let folder = named.canonicalize()?;
    let chain: Vec<&Path> = folder.ancestors().collect();
    for dir in chain.into_iter().rev() {
        let m = fs::symlink_metadata(dir)?;
        if !m.is_dir() || m.uid() != 0 || m.mode() & 0o022 != 0 {
            return Err("invalid trust folder".into());
        }
    }
    Ok(folder.join(key.file_name().ok_or("invalid trust path")?))
}
/// The key in a file `openssl pkey -pubout` wrote.
fn public_key(source: &[u8]) -> Option<VerifyingKey> {
    let body = std::str::from_utf8(source)
        .ok()?
        .trim()
        .strip_prefix("-----BEGIN PUBLIC KEY-----")?
        .strip_suffix("-----END PUBLIC KEY-----")?;
    let body: String = body.split_ascii_whitespace().collect();
    let der = STANDARD.decode(body).ok()?;
    VerifyingKey::from_bytes(der.strip_prefix(&SPKI)?.try_into().ok()?).ok()
}
pub fn verify(dir: &Path) -> ResultHD<Value> {
    let p = &trusted(Path::new(TRUST))?;
    let m = fs::symlink_metadata(p).map_err(|_| UNAVAILABLE)?;
    if !m.is_file() || m.uid() != 0 || m.mode() & 0o022 != 0 {
        return Err("invalid trust ownership".into());
    }
    check(
        dir,
        &public_key(&bytes(p, 1024)?).ok_or("invalid trust key")?,
    )
}
fn check(dir: &Path, key: &VerifyingKey) -> ResultHD<Value> {
    let manifest = bytes(&dir.join("MANIFEST.json"), 65536)?;
    let text = bytes(&dir.join("MANIFEST.json.sig"), 256)?;
    let sig = STANDARD
        .decode(text.trim_ascii())
        .ok()
        .and_then(|raw| Signature::from_slice(&raw).ok())
        .ok_or("invalid signature encoding")?;
    key.verify_strict(&manifest, &sig)
        .map_err(|_| "invalid release signature")?;
    let v = harnessdoctor_release::read(&manifest).ok_or("invalid release identity")?;
    for a in &v.artifacts {
        let mut digest = Sha256::new();
        io::copy(&mut file(&dir.join(&a.file), 512 << 20)?, &mut digest)?;
        if a.sha256 != format!("{:x}", digest.finalize()) {
            return Err("release digest mismatch".into());
        }
    }
    let platforms: Vec<&str> = v.artifacts.iter().map(|a| a.platform).collect();
    Ok(
        json!({"product":install::PRODUCT,"version":v.version,"artifacts":platforms,"manifestSha256":format!("{:x}",Sha256::digest(&manifest)),"activation":"blocked"}),
    )
}
/// The fixture is the output of `scripts/write-manifest.sh` and
/// `scripts/sign-release.sh` with a key that was then destroyed.
#[test]
fn published_formats() {
    let fixture = Path::new(env!("CARGO_MANIFEST_DIR")).join("fixtures/signed-release");
    let pem = fs::read(fixture.join("release-trust.pub")).unwrap();
    let key = public_key(&pem).unwrap();
    assert_eq!(check(&fixture, &key).unwrap()["version"], "1.0.0");
    assert!(public_key(key.as_bytes()).is_none(), "a bare key");
    assert!(public_key(&pem[..pem.len() - 8]).is_none(), "a cut file");

    let root = env::temp_dir().join(format!("ac.zeo.harnessdoctor.sign-{}", std::process::id()));
    fs::create_dir(&root).unwrap();
    for entry in fs::read_dir(&fixture).unwrap() {
        let entry = entry.unwrap();
        fs::copy(entry.path(), root.join(entry.file_name())).unwrap();
    }
    for name in [
        "harnessdoctor-1.0.0-collector-linux-arm64",
        "MANIFEST.json",
        "MANIFEST.json.sig",
    ] {
        let good = fs::read(root.join(name)).unwrap();
        let mut bad = good.clone();
        bad[0] ^= 1;
        fs::write(root.join(name), bad).unwrap();
        assert!(check(&root, &key).is_err(), "{name}");
        fs::write(root.join(name), good).unwrap();
    }
    assert!(check(&root, &key).is_ok());
    fs::remove_file(root.join("harnessdoctor-1.0.0.zip")).unwrap();
    assert!(check(&root, &key).is_err(), "a file not there");
    fs::remove_dir_all(root).unwrap()
}
#[test]
fn trust_folders() {
    // Root owns these; the tests do not run as root.
    assert!(trusted(Path::new("/usr/share/key")).is_ok());
    let root = env::temp_dir().join(format!("ac.zeo.harnessdoctor.trust-{}", std::process::id()));
    fs::create_dir(&root).unwrap();
    assert!(trusted(&root.join("key")).is_err(), "a folder of our own");
    std::os::unix::fs::symlink("/usr/share", root.join("link")).unwrap();
    assert!(trusted(&root.join("link/key")).is_err(), "a linked folder");
    assert!(trusted(&root.join("absent/key")).is_err());
    fs::remove_dir_all(root).unwrap()
}
