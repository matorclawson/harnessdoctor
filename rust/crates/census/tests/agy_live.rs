//! `contracts/v1/collector/agy-live.json`: what an `agy` conversation record and
//! a status line say, and the record as read from disk.

mod json;

use std::os::unix::fs::MetadataExt;

use harnessdoctor_census::agy::{conversation, reply, turn, WINDOW};
use harnessdoctor_census::status::{model, show};
use harnessdoctor_census::usage::Usage;

#[test]
fn agy_live_cases() {
    let path = format!(
        "{}/../../../contracts/v1/collector/agy-live.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let screen = case["log"].text().as_bytes();
        let got = match case["kind"].text() {
            "turn" => {
                let got = reply(screen).unwrap_or_default();
                assert_eq!(got.tokens, case["wantTokens"].number(), "{name}");
                assert_eq!(WINDOW, case["wantWindow"].number(), "{name}");
                (got.model, got.effort)
            }
            "status" => model(case["cli"].text(), screen).unwrap_or_default(),
            "shown" => {
                let cli = case["cli"].text();
                let mut usage = Usage::default();
                usage.ran(case["model"].text(), case["effort"].text(), 1);
                let (name, effort) = model(cli, screen).unwrap_or_default();
                show(&mut usage, cli, &name, &effort, 2);
                (usage.model, usage.effort)
            }
            other => panic!("{name}: kind {other}"),
        };
        let want = (case["want"].text(), case["wantEffort"].text());
        assert_eq!((got.0.as_str(), got.1.as_str()), want, "{name}");
    }
}

#[test]
fn the_latest_reply_of_the_open_conversation_is_read() {
    let home = std::env::temp_dir().join(format!("hd-agy-live-{}", std::process::id()));
    let folder = home.join(".gemini/antigravity-cli/brain/01234567-89ab-cdef-0123-456789abcdef");
    let logs = folder.join(".system_generated/logs");
    std::fs::create_dir_all(&logs).unwrap();
    let record = logs.join("transcript.jsonl");
    let line = |tokens: u32| {
        format!(
            "{{\"model\": \"gemini-4-neon-max\", \"created_at\": \"2026-12-09T22:02:28Z\", \"input_tokens\": {tokens}}}\n"
        )
    };
    let first = line(10) + &"x".repeat(2 << 20) + "\n" + &line(20);
    std::fs::write(&record, format!("{first}{{\"type\": \"USER_INPUT\"}}\n")).unwrap();

    let held = folder.join("scratch/file");
    let files = ["/dev/null", held.to_str().unwrap()];
    assert_eq!(conversation(&files).as_deref(), record.to_str());
    assert_eq!(conversation(&["/h/notes"]), None);

    let owner = std::fs::metadata(&record).unwrap().uid();
    let got = turn(&record, owner).unwrap();
    assert_eq!((got.tokens, got.effort.as_str()), (20, "max"));
    assert_eq!(got.offset, first.len() as i64 - 1);
    assert_eq!(turn(&record, owner.wrapping_add(1)), None);
    std::fs::remove_dir_all(&home).unwrap();
}
