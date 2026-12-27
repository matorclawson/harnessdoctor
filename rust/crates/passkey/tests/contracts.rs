//! `contracts/v1/server/passkey.json`.

#[path = "../../census/tests/json/mod.rs"]
mod json;

use harnessdoctor_passkey::{authenticator, client_data, Challenges, Kind};
use json::Json;

fn number(value: &Json) -> i64 {
    match value {
        Json::Number(n) => *n,
        other => panic!("not a number: {other:?}"),
    }
}

fn kind(value: &Json) -> Kind {
    match value.text() {
        "registration" => Kind::Registration,
        "assertion" => Kind::Assertion,
        other => panic!("{other}"),
    }
}

fn bytes(hex: &str) -> Vec<u8> {
    (0..hex.len() / 2)
        .map(|i| u8::from_str_radix(&hex[2 * i..2 * i + 2], 16).unwrap())
        .collect()
}

#[test]
fn passkey_cases() {
    let path = format!(
        "{}/../../../contracts/v1/server/passkey.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    for key in ["client", "authenticator", "challenges"] {
        assert!(!cases[key].list().is_empty(), "{key}");
    }
    for case in cases["client"].list() {
        let origins: Vec<&str> = case["origins"].list().iter().map(|o| o.text()).collect();
        let got = client_data(
            case["json"].text().as_bytes(),
            kind(&case["kind"]),
            case["challenge"].text(),
            &origins,
        );
        assert_eq!(Json::Bool(got), case["want"], "{}", case["name"].text());
    }
    for case in cases["authenticator"].list() {
        let got = authenticator(
            &bytes(case["hex"].text()),
            kind(&case["kind"]),
            case["rp_id"].text(),
            u32::try_from(number(&case["stored"])).unwrap(),
        );
        let want = match &case["want"] {
            Json::Null => None,
            n => Some(u32::try_from(number(n)).unwrap()),
        };
        assert_eq!(got, want, "{}", case["name"].text());
    }
    for case in cases["challenges"].list() {
        let mut waiting = Challenges::default();
        for (i, step) in case["steps"].list().iter().enumerate() {
            let (value, kind, at) = (
                step["value"].text(),
                kind(&step["kind"]),
                number(&step["at"]),
            );
            match step["op"].text() {
                "issue" => waiting.issue(value, kind, at),
                "take" => {
                    let got = waiting.take(value, kind, at);
                    let name = case["name"].text();
                    assert_eq!(Json::Bool(got), step["want"], "{name} step {i}");
                }
                other => panic!("{other}"),
            }
        }
    }
}

#[test]
fn only_so_many_challenges_wait() {
    let mut waiting = Challenges::default();
    for i in 0..65 {
        waiting.issue(&i.to_string(), Kind::Assertion, 0);
    }
    assert!(!waiting.take("0", Kind::Assertion, 1));
    assert!(waiting.take("1", Kind::Assertion, 1));
    assert!(waiting.take("64", Kind::Assertion, 1));
}
