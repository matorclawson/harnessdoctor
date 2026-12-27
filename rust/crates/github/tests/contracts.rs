//! `contracts/v1/server/github-app.json`.

#[path = "../../census/tests/json/mod.rs"]
mod json;

use harnessdoctor_github::{answer, command, installation, signing_input, token, Command};
use json::Json;

fn number(value: &Json) -> Option<i64> {
    match value {
        Json::Number(n) => Some(*n),
        _ => None,
    }
}

fn optional(value: &Json) -> Option<&str> {
    (*value != Json::Null).then(|| value.text())
}

#[test]
fn github_app_cases() {
    let path = format!(
        "{}/../../../contracts/v1/server/github-app.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    for key in ["commands", "claims", "installations", "tokens", "answers"] {
        assert!(!cases[key].list().is_empty(), "{key}");
    }
    for case in cases["commands"].list() {
        let (name, want) = (case["name"].text(), &case["want"]);
        let args: Vec<&str> = case["args"].list().iter().map(|a| a.text()).collect();
        match (want["kind"].text(), command(&args)) {
            ("version", Some(Command::Version)) | ("refused", None) => {}
            ("query", Some(Command::Query { owner, body })) => {
                assert_eq!(owner, want["owner"].text(), "{name}");
                let body = json::parse(std::str::from_utf8(&body).unwrap());
                assert_eq!(body, want["body"], "{name}");
            }
            (kind, got) => panic!("{name}: want {kind}, got {got:?}"),
        }
    }
    for case in cases["claims"].list() {
        let got = signing_input(case["app"].text(), number(&case["now"]).unwrap());
        assert_eq!(
            got.as_deref(),
            optional(&case["want"]),
            "{}",
            case["name"].text()
        );
    }
    for case in cases["installations"].list() {
        let got = installation(case["answer"].text().as_bytes(), case["owner"].text());
        assert_eq!(got, number(&case["want"]), "{}", case["name"].text());
    }
    for case in cases["tokens"].list() {
        let got = token(case["answer"].text().as_bytes());
        assert_eq!(
            got.as_deref(),
            optional(&case["want"]),
            "{}",
            case["name"].text()
        );
    }
    for case in cases["answers"].list() {
        let (name, want) = (case["name"].text(), &case["want"]);
        let status = u16::try_from(number(&case["status"]).unwrap()).unwrap();
        let body = case["body"].text().as_bytes();
        let got = answer(status, optional(&case["remaining"]), body);
        assert_eq!(Some(i64::from(got.exit)), number(&want["exit"]), "{name}");
        let printed = want["stdout"] == Json::Bool(true);
        assert_eq!(got.stdout, if printed { body } else { b"" }, "{name}");
        // The server looks for these words, in this order.
        let lower = got.stderr.to_lowercase();
        let says = if lower.is_empty() {
            ""
        } else if lower.contains("rate limit") {
            "rate-limit"
        } else if lower.contains("gh auth login") || lower.contains("authentication") {
            "sign-in"
        } else if lower.contains("could not resolve to a repository") {
            "not-found"
        } else {
            "unavailable"
        };
        assert_eq!(says, want["says"].text(), "{name}");
    }
}
