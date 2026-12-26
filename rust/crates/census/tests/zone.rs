//! `contracts/v1/collector/zone.json`: what Unix time a local time is, in a
//! zone given as the bytes of its file. The expected values are what Go 1.27's
//! `time.LoadLocationFromTZData` and `time.Date` give; none where Go reads no
//! zone.

mod json;

use harnessdoctor_census::{agy::Stamp, zone::Zone};

fn bytes(hex: &str) -> Vec<u8> {
    (0..hex.len())
        .step_by(2)
        .map(|i| u8::from_str_radix(&hex[i..i + 2], 16).unwrap())
        .collect()
}

#[test]
fn zone_cases() {
    let path = format!(
        "{}/../../../contracts/v1/collector/zone.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let zone = Zone::parse(&bytes(case["file"].text()));
        // A case with no time is a file that is not read.
        if case["want"] == json::Json::Null {
            assert_eq!(zone, None, "{name}");
            continue;
        }
        let zone = zone.unwrap_or_else(|| panic!("{name}: not read"));
        let s = case["stamp"].list();
        let part = |i: usize| s[i].number();
        let stamp = Stamp {
            year: part(0),
            month: part(1) as u32,
            day: part(2) as u32,
            hour: part(3) as u32,
            minute: part(4) as u32,
            second: part(5) as u32,
        };
        assert_eq!(zone.unix(stamp), case["want"].number(), "{name}");
    }
}

#[test]
fn a_file_cut_short_or_not_a_zone_is_none() {
    assert_eq!(Zone::parse(b""), None);
    assert_eq!(Zone::parse(&[0; 100]), None);
    let path = format!(
        "{}/../../../contracts/v1/collector/zone.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let cases = json::parse(&std::fs::read_to_string(path).unwrap());
    let whole = bytes(cases.list()[0]["file"].text());
    // All but the closing rule line is needed.
    for end in 0..whole.len() - 2 {
        assert_eq!(Zone::parse(&whole[..end]), None, "{end}");
    }
}
