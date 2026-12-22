//! The sweeps over a transcript, as the Go tests of `tail` run them.

use std::path::PathBuf;

use harnessdoctor_census::tail::{tail, WINDOW};
use harnessdoctor_census::usage::Usage;

fn file(name: &str, body: &str) -> PathBuf {
    let p = PathBuf::from(env!("CARGO_TARGET_TMPDIR")).join(name);
    std::fs::write(&p, body).unwrap();
    p
}

fn reply(tokens: i64, extra: i64) -> String {
    format!("{{\"type\":\"assistant\",\"timestamp\":\"2026-01-01T00:00:00Z\",\"message\":{{\"model\":\"claude-sonnet-5-5\",\"usage\":{{\"input_tokens\":{tokens},\"cache_read_input_tokens\":{extra}}}}}}}\n")
}

#[test]
fn incremental_usage() {
    let path = file("incremental", "");
    let line = r#"{"type":"assistant","timestamp":"2026-01-01T10:00:00Z","message":{"content":"X","usage":{"input_tokens":5,"cache_read_input_tokens":6,"cache_creation_input_tokens":7}}}"#;
    std::fs::write(&path, line).unwrap();
    let mut w = 0;
    let (u, e) = tail(&path, "Claude Code", Usage::default(), &mut w);
    assert!(e.is_ok() && u.offset == 0);
    std::fs::write(&path, format!("{line}\n")).unwrap();
    let (u, e) = tail(&path, "Claude Code", u, &mut w);
    assert!(e.is_ok());
    assert_eq!((u.tokens, u.offset), (18, line.len() as i64 + 1));
    let (again, _) = tail(&path, "Claude Code", u.clone(), &mut w);
    assert_eq!(again, u);
    let old = path.with_extension("old");
    std::fs::rename(&path, &old).unwrap();
    let codex = r#"{"type":"event_msg","timestamp":"2026-01-01T10:00:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":30,"cached_input_tokens":20},"model_context_window":400}}}"#;
    std::fs::write(&path, format!("{codex}\n")).unwrap();
    let (u2, _) = tail(&path, "Codex", u, &mut w);
    assert!(u2.tokens == 30 && w == 400 && u2.file != again.file);
}

#[test]
fn a_new_session_shows_no_context_until_its_first_reply() {
    let old = file("old.jsonl", &reply(1, 966000));
    let mut w = 0;
    let (u, _) = tail(&old, "Claude Code", Usage::default(), &mut w);
    assert_eq!(u.tokens, 966001);
    let fresh = file(
        "new.jsonl",
        "{\"type\":\"user\",\"timestamp\":\"2026-01-02T00:00:00Z\"}\n",
    );
    let (u, _) = tail(&fresh, "Claude Code", u, &mut w);
    assert_eq!((u.tokens, u.at), (0, 0));
    std::fs::write(
        &fresh,
        format!(
            "{{\"type\":\"user\",\"timestamp\":\"2026-01-02T00:00:00Z\"}}\n{}",
            reply(1, 500)
        ),
    )
    .unwrap();
    let (u, _) = tail(&fresh, "Claude Code", u, &mut w);
    assert_eq!(u.tokens, 501);
}

#[test]
fn a_long_transcript_is_read_from_near_its_end() {
    let pad = format!("{{\"type\":\"other\",\"pad\":\"{}\"}}\n", "x".repeat(1000));
    let body = reply(1, 0) + &pad.repeat(9000) + &reply(7, 0);
    let path = file("long.jsonl", &body);
    let mut w = 0;
    let (u, e) = tail(&path, "Claude Code", Usage::default(), &mut w);
    assert!(e.is_ok());
    assert_eq!((u.tokens, w, u.offset), (7, 1_000_000, body.len() as i64));
}

#[test]
fn a_line_longer_than_a_sweep_is_passed_over() {
    let first = reply(1, 0).replace(",\"cache_read_input_tokens\":0", "");
    let path = file("sweeps.jsonl", &first);
    let mut w = 0;
    let (mut u, _) = tail(&path, "Claude Code", Usage::default(), &mut w);
    let body =
        first.clone() + &"x".repeat(3 * WINDOW as usize) + "\n" + &first.replacen(":1}", ":2}", 1);
    std::fs::write(&path, &body).unwrap();
    let mut sweeps = 0;
    while u.offset < body.len() as i64 {
        let was = u.offset;
        let (next, e) = tail(&path, "Claude Code", u, &mut w);
        u = next;
        assert!(
            e.is_ok() && u.offset > was && u.offset - was <= WINDOW + (1 << 16) && sweeps <= 8,
            "{was} {}",
            u.offset
        );
        sweeps += 1;
    }
    assert_eq!(u.tokens, 2);
}

#[test]
fn a_codex_version_comes_from_the_start_of_a_long_rollout() {
    let head = "{\"type\":\"session_meta\",\"timestamp\":\"2026-01-01T00:00:00Z\",\"payload\":{\"cli_version\":\"0.167.1\"}}\n";
    let filler = format!(
        "{{\"type\":\"other\",\"timestamp\":\"2026-01-01T00:00:00Z\",\"text\":\"{}\"}}\n",
        "x".repeat(1000)
    );
    let turn = "{\"type\":\"turn_context\",\"timestamp\":\"2026-01-01T00:00:09Z\",\"payload\":{\"model\":\"example-model-1\",\"effort\":\"high\"}}\n";
    let path = file(
        "rollout.jsonl",
        &format!("{head}{}{turn}", filler.repeat(WINDOW as usize / 1000)),
    );
    let mut w = 0;
    let (u, e) = tail(&path, "Codex", Usage::default(), &mut w);
    assert!(e.is_ok());
    assert!(u.model == "example-model-1" && u.version == "0.167.1" && u.model_open);
}
