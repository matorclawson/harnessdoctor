//! `contracts/v1/collector/transcripts.json`: which transcript a harness process
//! writes. The Go program runs the same file.

mod json;

use std::fs;
use std::os::unix::fs::{symlink, MetadataExt};
use std::path::{Path, PathBuf};

use harnessdoctor_census::transcripts::{of, unshared, Held};
use json::Json;

#[test]
fn transcript_cases() {
    let path = format!(
        "{}/../../../contracts/v1/collector/transcripts.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    let base = std::env::temp_dir().join(format!("hd-transcripts-{}", std::process::id()));
    for case in cases.list() {
        let name = case["name"].text();
        let home = base.join(name);
        fs::create_dir_all(&home).unwrap();
        let account = fs::metadata(&home).unwrap().uid();
        let at = |p: &str| match p {
            "" => PathBuf::new(),
            p => home.join(p),
        };
        let parent = |p: &Path| fs::create_dir_all(p.parent().unwrap()).unwrap();
        let Json::Object(files) = &case["files"] else {
            panic!("{name}: files")
        };
        for (file, content) in files {
            parent(&at(file));
            fs::write(at(file), content.text()).unwrap();
        }
        let Json::Object(links) = &case["links"] else {
            panic!("{name}: links")
        };
        for (link, target) in links {
            parent(&at(link));
            symlink(at(target.text()), at(link)).unwrap();
        }
        let number = |v: &Json| match v {
            Json::Number(n) => Some(*n),
            _ => None,
        };
        let open: Vec<PathBuf> = case["open"].list().iter().map(|p| at(p.text())).collect();
        let got = of(
            &home,
            case["cli"].text(),
            number(&case["pid"]).unwrap(),
            number(&case["began"]),
            &open,
            account,
        );
        let want = &case["want"];
        assert_eq!(got.path, at(want["path"].text()), "{name}");
        assert_eq!(got.config, at(want["config"].text()), "{name}");
        assert_eq!(Some(got.started), number(&want["started"]), "{name}");
        assert_eq!(Json::Bool(got.unknown), want["unknown"], "{name}");
    }
    fs::remove_dir_all(base).unwrap();
}

/// `contracts/v1/collector/shared.json`: a transcript two rows would show.
#[test]
fn shared_cases() {
    let path = format!(
        "{}/../../../contracts/v1/collector/shared.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    let base = std::env::temp_dir().join(format!("hd-shared-{}", std::process::id()));
    for case in cases.list() {
        let name = case["name"].text();
        let home = base.join(name);
        fs::create_dir_all(&home).unwrap();
        let account = fs::metadata(&home).unwrap().uid();
        let object = |key: &str| match &case[key] {
            Json::Object(members) => members,
            other => panic!("{name}: {key} is {other:?}"),
        };
        let parent = |p: &Path| fs::create_dir_all(p.parent().unwrap()).unwrap();
        for (file, content) in object("files") {
            parent(&home.join(file));
            fs::write(home.join(file), content.text()).unwrap();
        }
        for (link, target) in object("links") {
            parent(&home.join(link));
            symlink(home.join(target.text()), home.join(link)).unwrap();
        }
        for (link, target) in object("hard") {
            fs::hard_link(home.join(target.text()), home.join(link)).unwrap();
        }
        let configured: Vec<PathBuf> = object("configured")
            .values()
            .map(|p| home.join(p.text()))
            .collect();
        let paths: Vec<(&str, &str, PathBuf)> = object("found")
            .iter()
            .map(|(row, t)| (row.as_str(), t["cli"].text(), home.join(t["path"].text())))
            .collect();
        let found = paths
            .iter()
            .map(|(row, cli, path)| {
                let home = home.as_path();
                (*row, Held { cli, home, path })
            })
            .collect();
        let got: Vec<&str> = unshared(&found, &configured, account).into_keys().collect();
        let want: Vec<&str> = case["want"].list().iter().map(|r| r.text()).collect();
        assert_eq!(got, want, "{name}");
    }
    fs::remove_dir_all(base).unwrap();
}
