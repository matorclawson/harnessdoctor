//! `latest_activity` reads a transcript from its end, as `activity_test.go` does.

use harnessdoctor_census::activity::{latest_activity, READ};

#[test]
fn latest_activity_reads_from_the_end() {
    let path = format!("{}/activity-log.jsonl", env!("CARGO_TARGET_TMPDIR"));
    let said = |t: &str| {
        format!("{{\"type\":\"assistant\",\"message\":{{\"content\":[{{\"type\":\"text\",\"text\":\"{t}\"}}]}}}}\n")
    };
    let body = said("first")
        + &said("second")
        + "{\"type\":\"user\",\"message\":{\"content\":\"a prompt\"}}\n{\"type\":\"assistant\",\"mess";
    let cases = [
        (body, "second".to_string()),
        (
            said("old") + &" ".repeat(READ as usize) + "\n",
            String::new(),
        ),
        (
            "x".repeat(READ as usize) + "\n" + &said("after a long line"),
            "after a long line".to_string(),
        ),
        (String::new(), String::new()),
    ];
    for (body, want) in cases {
        std::fs::write(&path, body).unwrap();
        let mut f = std::fs::File::open(&path).unwrap();
        assert_eq!(latest_activity(&mut f, "Claude Code"), want);
    }
}
