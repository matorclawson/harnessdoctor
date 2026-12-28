//! `contracts/v1/collector/sweep.json`. The Go program runs the same file.

mod json;

use harnessdoctor_census::sweep::parse;
use json::Json;

#[test]
fn sweep() {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../contracts/v1/collector/sweep.json"
    );
    let cases = json::parse(&std::fs::read_to_string(path).unwrap());
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let (server, panes) = parse(case["listing"].text().as_bytes());
        assert_eq!(server, case["server"].text(), "{name}");
        let want = case["panes"].object();
        assert!(panes.keys().eq(want.keys()), "{name}: {panes:?}");
        for (id, got) in &panes {
            let want = &want[id];
            let sessions: Vec<&str> = want["sessions"].list().iter().map(Json::text).collect();
            assert_eq!(
                (
                    got.pane.pid,
                    got.pane.dead,
                    &got.path[..],
                    &got.pane.state[..],
                    &got.pane.rule[..],
                    got.pane.activity,
                ),
                (
                    want["pid"].number(),
                    want["dead"].flag(),
                    want["path"].text(),
                    want["state"].text(),
                    want["rule"].text(),
                    want["activity"].number(),
                ),
                "{name}: {id}"
            );
            assert_eq!(got.pane.sessions, sessions, "{name}: {id}");
        }
    }
}
