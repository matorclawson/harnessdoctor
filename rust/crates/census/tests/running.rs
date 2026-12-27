//! `contracts/v1/collector/census-facts.json`: what each harness process is
//! running. The Go program runs the same file.

mod json;

use std::collections::BTreeMap;
use std::fs;
use std::os::unix::fs::MetadataExt;
use std::path::PathBuf;

use harnessdoctor_census::running::{facts, Record, Running};
use json::Json;

/// As the census prints it: a number of zero and a false are left out.
fn printed(r: Record) -> Json {
    let text = |v: &str| Json::Text(v.into());
    let mut members = BTreeMap::from([
        ("source".to_string(), text(r.source)),
        ("version".to_string(), text(&r.version)),
        ("model".to_string(), text(&r.model)),
        ("effort".to_string(), text(&r.effort)),
        ("config".to_string(), text(&r.config)),
        ("config_email".to_string(), text(&r.config_email)),
    ]);
    for (name, n) in [
        ("model_at", r.model_at),
        ("model_since", r.model_since),
        ("started", r.started),
    ] {
        if n != 0 {
            members.insert(name.into(), Json::Number(n));
        }
    }
    if r.or_earlier {
        members.insert("model_since_or_earlier".into(), Json::Bool(true));
    }
    Json::Object(members)
}

#[test]
fn census_fact_cases() {
    let path = format!(
        "{}/../../../contracts/v1/collector/census-facts.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    let base = std::env::temp_dir().join(format!("hd-running-{}", std::process::id()));
    for case in cases.list() {
        let name = case["name"].text();
        let home = base.join(name);
        fs::create_dir_all(&home).unwrap();
        let account = fs::metadata(&home).unwrap().uid();
        let Json::Object(files) = &case["files"] else {
            panic!("{name}: files")
        };
        for (file, content) in files {
            let file = home.join(file);
            fs::create_dir_all(file.parent().unwrap()).unwrap();
            fs::write(file, content.text()).unwrap();
        }
        let number = |v: &Json| match v {
            Json::Number(n) => Some(*n),
            _ => None,
        };
        let processes = case["processes"].list();
        let args: Vec<Vec<&str>> = processes
            .iter()
            .map(|p| p["args"].list().iter().map(|a| a.text()).collect())
            .collect();
        let open: Vec<Vec<PathBuf>> = processes
            .iter()
            .map(|p| {
                p["open"]
                    .list()
                    .iter()
                    .map(|f| home.join(f.text()))
                    .collect()
            })
            .collect();
        let running: Vec<Running> = processes
            .iter()
            .enumerate()
            .map(|(i, p)| Running {
                cli: p["cli"].text(),
                pid: number(&p["pid"]).unwrap(),
                args: &args[i],
                began: number(&p["began"]),
                open: &open[i],
            })
            .collect();
        let got: BTreeMap<String, Json> = facts(&home, &running, case["emails"].flag(), account)
            .into_iter()
            .zip(&running)
            .map(|(record, r)| (r.pid.to_string(), printed(record)))
            .collect();
        assert_eq!(Json::Object(got), case["want"], "{name}");
    }
    fs::remove_dir_all(base).unwrap();
}
