//! `contracts/v1/collector/screen-rules.json`: the shipped rules over screens.

mod json;

use std::path::Path;

use std::collections::BTreeMap;

use harnessdoctor_census::screen::{classify, load, load_file, Rule, FILE_LIMIT};
use json::Json;

fn read(path: &str) -> json::Json {
    let path = format!("{}/../../../{path}", env!("CARGO_MANIFEST_DIR"));
    json::parse(&std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}")))
}

fn shipped() -> Vec<Rule> {
    let path = format!("{}/../../../config/rules.json", env!("CARGO_MANIFEST_DIR"));
    let file = std::fs::read(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    load(&file).unwrap_or_else(|e| panic!("{e}")).rules
}

#[test]
fn screen_rules() {
    let rules = shipped();
    let cases = read("contracts/v1/collector/screen-rules.json");
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let (state, rule) = classify(&rules, case["screen"].text());
        assert_eq!(
            (state, rule),
            (case["want"]["state"].text(), case["want"]["rule"].text()),
            "{}",
            case["name"].text()
        );
    }
}

#[test]
fn a_pattern_it_cannot_read_is_an_error() {
    for pattern in [
        "\\w",
        "\\z",
        "[[:alpha:]]",
        "(?=a)",
        "(?P<n>a)",
        "(?U)a",
        "\\pL",
        "a**",
        "*a",
        "(a",
        "a)",
        "[a",
        "a{2,1}",
        "a{1001}",
        "a{x}",
        "[z-a]",
    ] {
        assert!(Rule::new("r", "s", 1, pattern).is_err(), "{pattern}");
    }
}

#[test]
fn folding_and_size_are_go_s_or_refused() {
    let matches = |pattern: &str, screen: &str| {
        let rule = Rule::new("r", "s", 0, pattern).unwrap_or_else(|e| panic!("{pattern}: {e}"));
        classify(&[rule], screen).1 == "r"
    };
    // What Go folds an ASCII letter to.
    for (pattern, screen) in [
        ("(?i)k", "\u{212a}"),
        ("(?i)[a-z]", "\u{17f}"),
        ("(?i)S", "\u{17f}"),
        ("(?i)you’ve ⚠", "YOU’VE ⚠"),
        ("(a{100}){10}", &"a".repeat(1000)),
    ] {
        assert!(matches(pattern, screen), "{pattern}");
    }
    assert!(!matches("(?i)[^s]", "\u{17f}"));
    let deep = "(".repeat(100_000);
    for pattern in [
        "(?i)é",
        "(?i)\u{212a}",
        "(?i)\u{17f}",
        "(?i)[à-ö]",
        "(?i)[^é]",
        "(a{1000}){1000}",
        "((a{10}){10}){11}",
        "(a{100,}){11}",
        "((((a{1000}){1000}){1000}){1000}){1000}",
        &"a{1000}".repeat(20),
        &deep,
    ] {
        assert!(Rule::new("r", "s", 1, pattern).is_err(), "{pattern:.40}");
    }
}

/// What was read, as the cases put it.
fn reading(file: &str) -> Json {
    let Ok(read) = load(file.as_bytes()) else {
        return Json::Text("refused".into());
    };
    let rules = read.rules.iter().map(|r| {
        Json::List(vec![
            Json::Text(r.id().into()),
            Json::Text(r.state().into()),
            Json::Number(i64::try_from(r.lines()).expect("lines")),
            Json::Bool(r.matches("ab\nready> ")),
        ])
    });
    Json::Object(BTreeMap::from([
        ("revision".into(), Json::Text(read.revision.clone())),
        ("rules".into(), Json::List(rules.collect())),
    ]))
}

#[test]
fn rules_files() {
    let cases = read("contracts/v1/collector/rules-file.json");
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        assert_eq!(
            reading(case["file"].text()),
            case["want"],
            "{}",
            case["name"].text()
        );
    }
}

#[test]
fn a_file_go_would_mend_or_merge_is_refused() {
    let deep = "[".repeat(100_000);
    for file in [
        br#"{"version":2,"rules":[{"pattern":"a"}],"Rules":[{}]}"#.as_slice(),
        br#"{"version":2,"rules":[{"pattern":"a","id":"x","ID":"y"}]}"#,
        br#"{"version":2,"rules":[{"id":"\ud800","pattern":"a"}]}"#,
        b"{\"version\":2,\"rules\":[{\"id\":\"\xff\",\"pattern\":\"a\"}]}",
        deep.as_bytes(),
    ] {
        assert!(load(file).is_err(), "{:.60}", String::from_utf8_lossy(file));
    }
}

#[test]
fn a_rules_file_is_read_within_bounds() {
    let shipped = concat!(env!("CARGO_MANIFEST_DIR"), "/../../../config/rules.json");
    let rules = load_file(Path::new(shipped))
        .expect("the shipped rules")
        .rules;
    assert!(!rules.is_empty());

    let dir = std::env::temp_dir().join(format!("hd-rules-{}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    let refused = |path: &Path| load_file(path).err().expect("refused");
    assert!(refused(&dir).ends_with("not a regular file"));
    assert!(refused(&dir.join("absent")).contains("absent"));

    // A good file padded to the limit is read; one byte more is not.
    let file = dir.join("rules.json");
    let mut source = std::fs::read(shipped).unwrap();
    source.resize(FILE_LIMIT as usize, b' ');
    std::fs::write(&file, &source).unwrap();
    assert_eq!(
        load_file(&file).expect("at the limit").rules.len(),
        rules.len()
    );
    source.push(b' ');
    std::fs::write(&file, &source).unwrap();
    assert!(refused(&file).ends_with("bytes"));

    // Opening a pipe would wait for a writer that never comes. Nothing looks at
    // the path before it is opened, so this is also a file swapped for a pipe.
    let pipe = dir.join("pipe");
    let made = std::process::Command::new("mkfifo").arg(&pipe).status();
    assert!(made.expect("mkfifo").success());
    let (done, waited) = std::sync::mpsc::channel();
    let opened = pipe.clone();
    std::thread::spawn(move || done.send(load_file(&opened).err()));
    let error = waited
        .recv_timeout(std::time::Duration::from_secs(10))
        .expect("the pipe was waited on");
    assert!(error.expect("refused").ends_with("not a regular file"));
    std::fs::remove_dir_all(&dir).unwrap();
}
