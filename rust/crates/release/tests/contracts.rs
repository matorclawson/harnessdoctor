//! `contracts/v1/server/release-manifest.json`.

#[path = "../../census/tests/json/mod.rs"]
mod json;

use harnessdoctor_release::{is, read, Artifact};
use json::Json;

#[test]
fn release_manifest_cases() {
    let path = format!(
        "{}/../../../contracts/v1/server/release-manifest.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases["manifests"].list().is_empty());
    assert!(!cases["files"].list().is_empty());
    for case in cases["manifests"].list() {
        let (name, want) = (case["name"].text(), &case["want"]);
        let got = read(case["manifest"].text().as_bytes());
        let Some(got) = got else {
            assert_eq!(*want, Json::Null, "{name}: refused");
            continue;
        };
        assert_ne!(*want, Json::Null, "{name}: read {got:?}");
        assert_eq!(got.version, want["version"].text(), "{name}");
        assert_eq!(got.commit, want["commit"].text(), "{name}");
        assert_eq!(got.released_at, want["released_at"].text(), "{name}");
        assert_eq!(got.artifacts.len(), 4, "{name}");
        for artifact in &got.artifacts {
            let want = &want["files"][artifact.platform];
            assert_eq!(artifact.file, want["file"].text(), "{name}");
            assert_eq!(artifact.sha256, want["sha256"].text(), "{name}");
        }
    }
    for case in cases["files"].list() {
        let artifact = Artifact {
            platform: "server",
            file: String::new(),
            sha256: case["sha256"].text().into(),
        };
        let got = is(&artifact, case["content"].text().as_bytes());
        assert_eq!(Json::Bool(got), case["want"], "{}", case["name"].text());
    }
}

/// What `scripts/write-manifest.sh` writes, which its shell test holds to this file.
#[test]
fn the_written_manifest_is_read() {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../contracts/v1/server/release-manifest-written.json"
    );
    let manifest = harnessdoctor_release::read(&std::fs::read(path).unwrap()).unwrap();
    assert_eq!(manifest.version, "1.2.3");
    assert_eq!(manifest.artifacts.len(), 4);
}
