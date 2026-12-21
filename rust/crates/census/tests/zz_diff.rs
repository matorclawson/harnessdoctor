mod json;
use std::collections::BTreeMap;
use harnessdoctor_census::find::{SampledPane, Target};
use harnessdoctor_census::places::locate;
#[test]
fn zz() {
    let j = json::parse(&std::fs::read_to_string(std::env::var("DIFF_OUT").unwrap()).unwrap());
    let mut bad = 0;
    for c in j.list() {
        let rows: Vec<Target> = c["Rows"].list().iter().map(|r| Target {
            id: r["ID"].text().into(), pane: r["Pane"].text().into(), session: r["Session"].text().into(),
            name: r["Name"].text().into(), server: r["Tmux"].text().into(), followed: r["Followed"].flag(), ..Target::default() }).collect();
        let panes: BTreeMap<String, SampledPane> = c["Panes"].list().iter().map(|p| (p["ID"].text().into(),
            SampledPane { dead: p["Dead"].flag(), sessions: p["Sessions"].list().iter().map(|s| s.text().into()).collect(), ..SampledPane::default() })).collect();
        let got = locate(&rows, c["Server"].text(), &panes);
        let want = c["Want"].object();
        let same = got.len() == want.len() && want.iter().all(|(id, w)| got.get(id).is_some_and(|g|
            g.pane == w["Pane"].text() && g.rule == w["Rule"].text() && g.session == w["Session"].text() && g.server == w["Server"].text()));
        if !same { bad += 1; if bad < 4 { eprintln!("{:?}\n{:?}\n got {:?}\n want {:?}", c["Rows"], c["Panes"], got, want); } }
    }
    assert_eq!(bad, 0);
}
