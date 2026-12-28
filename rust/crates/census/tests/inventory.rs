//! `contracts/v1/collector/inventory.json`: the rows a sweep takes from an
//! inventory. The Go program runs the same file.

mod json;

use harnessdoctor_census::inventory::read;

#[test]
fn inventory() {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../contracts/v1/collector/inventory.json"
    );
    let cases = json::parse(&std::fs::read_to_string(path).unwrap());
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let got = read(case["inventory"].text().as_bytes());
        assert_eq!(got.is_err(), case["refused"].flag(), "{name}: {got:?}");
        let Ok(rows) = got else { continue };
        let got: Vec<_> = rows
            .iter()
            .map(|e| {
                let r = &e.row;
                (
                    [
                        &r.id, &e.cli, &e.host, &r.pane, &r.name, &r.session, &r.server,
                    ]
                    .map(String::as_str),
                    r.followed,
                )
            })
            .collect();
        let want: Vec<_> = case["want"]
            .list()
            .iter()
            .map(|w| {
                (
                    ["id", "cli", "host", "pane", "name", "session", "tmux"].map(|k| w[k].text()),
                    w["followed"].flag(),
                )
            })
            .collect();
        assert_eq!(got, want, "{name}");
    }
}
