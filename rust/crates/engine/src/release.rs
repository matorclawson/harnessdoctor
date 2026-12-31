//! Verify signed bytes before interpreting a release. Host mutation is outside this crate.
use super::*;
use ed25519_dalek::{Signature, VerifyingKey};
use sha2::{Digest, Sha256};
use std::os::unix::fs::MetadataExt;
const TRUST: &str = "/etc/ac.zeo/trust/release-trust.pub";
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
pub fn verify(dir: &Path) -> ResultHD<Value> {
    let p = &trusted(Path::new(TRUST))?;
    let m = fs::symlink_metadata(p).map_err(|_| UNAVAILABLE)?;
    if m.uid() != 0 || m.mode() & 0o022 != 0 {
        return Err("invalid trust ownership".into());
    }
    let source = bytes(p, 128)?;
    let key: [u8; 32] = if source.len() == 32 {
        source.try_into().unwrap()
    } else {
        let hex = std::str::from_utf8(&source)?.trim();
        if hex.len() != 64 || !hex.is_ascii() {
            return Err("invalid trust key".into());
        }
        let mut b = [0; 32];
        for (i, n) in b.iter_mut().enumerate() {
            *n = u8::from_str_radix(&hex[i * 2..i * 2 + 2], 16)?;
        }
        b
    };
    check(
        dir,
        &VerifyingKey::from_bytes(&key).map_err(|_| "invalid trust key")?,
    )
}
fn check(dir: &Path, key: &VerifyingKey) -> ResultHD<Value> {
    let manifest = bytes(&dir.join("MANIFEST.json"), 65536)?;
    let sig = Signature::from_slice(&bytes(&dir.join("MANIFEST.json.sig"), 64)?)
        .map_err(|_| "invalid signature size")?;
    key.verify_strict(&manifest, &sig)
        .map_err(|_| "invalid release signature")?;
    let v: Value = serde_json::from_slice(&manifest)?;
    if v["product"] != install::PRODUCT || v["schema"] != 1 {
        return Err("invalid release identity".into());
    }
    let version = semver::Version::parse(v["version"].as_str().unwrap_or(""))?;
    if !version.build.is_empty() {
        return Err("invalid release version".into());
    }
    let artifacts = v["artifacts"].as_array().ok_or("invalid artifact list")?;
    let mut seen = std::collections::BTreeSet::new();
    for a in artifacts {
        let platform = a["platform"].as_str().ok_or("invalid platform")?;
        if !matches!(
            platform,
            "linux-x86_64" | "linux-aarch64" | "darwin-x86_64" | "darwin-aarch64"
        ) || !seen.insert(platform)
        {
            return Err("invalid platform".into());
        }
        let name = format!("harnessdoctor-{version}-{platform}.tar.gz");
        if a["file"] != name {
            return Err("invalid release path".into());
        }
        let mut digest = Sha256::new();
        io::copy(&mut file(&dir.join(name), 512 << 20)?, &mut digest)?;
        if a["sha256"] != format!("{:x}", digest.finalize()) {
            return Err("release digest mismatch".into());
        }
    }
    let host = format!(
        "{}-{}",
        if cfg!(target_os = "macos") {
            "darwin"
        } else {
            "linux"
        },
        env::consts::ARCH
    );
    if !seen.contains(host.as_str()) {
        return Err("missing platform".into());
    }
    Ok(
        json!({"product":install::PRODUCT,"version":version.to_string(),"artifacts":seen,"manifestSha256":format!("{:x}",Sha256::digest(&manifest)),"activation":"blocked"}),
    )
}
#[test]
fn tamper_rejected() {
    use ed25519_dalek::{Signer, SigningKey};
    let root = env::temp_dir().join(format!("ac.zeo.harnessdoctor.sign-{}", std::process::id()));
    fs::create_dir(&root).unwrap();
    let mut seed = [0; 32];
    getrandom::fill(&mut seed).unwrap();
    let sk = SigningKey::from_bytes(&seed);
    let platform = format!(
        "{}-{}",
        if cfg!(target_os = "macos") {
            "darwin"
        } else {
            "linux"
        },
        env::consts::ARCH
    );
    let name = format!("harnessdoctor-1.0.0-{platform}.tar.gz");
    let data = b"test-only";
    let payload=json!({"schema":1,"product":install::PRODUCT,"version":"1.0.0","artifacts":[{"platform":platform,"file":name,"sha256":format!("{:x}",Sha256::digest(data))}]}).to_string();
    fs::write(root.join(&name), data).unwrap();
    fs::write(root.join("MANIFEST.json"), &payload).unwrap();
    let sig = root.join("MANIFEST.json.sig");
    fs::write(&sig, sk.sign(payload.as_bytes()).to_bytes()).unwrap();
    assert!(check(&root, &sk.verifying_key()).is_ok());
    fs::write(root.join(&name), b"tamper").unwrap();
    assert!(check(&root, &sk.verifying_key()).is_err());
    fs::write(root.join(&name), data).unwrap();
    fs::write(&sig, [0; 64]).unwrap();
    assert!(check(&root, &sk.verifying_key()).is_err());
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
