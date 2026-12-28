//! `contracts/v1/collector/sweep-run.json`: a sweep of a fake tmux. The Go
//! program runs the same file.

mod json;

use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::time::{Duration, Instant};

use harnessdoctor_census::capture::{take, Tmux};
use harnessdoctor_census::screen;
use json::Json;

/// A sequence stops at its first failing command, as tmux's does. Screens are
/// printed by the shell itself: a process for each pane would take a long
/// sequence past its second. Screens are
// printed by the shell itself: a process for each pane would take a long
// sequence past its second.
const FAKE: &str = r#"#!/bin/sh
d='{dir}'
[ "$1" = list-panes ] && { echo list >>$d/log; /bin/cat $d/listing; /bin/cat $d/stderr >&2; exit {exit}; }
kind=one
[ "$1" = display-message ] && kind=sequence
asked=$kind
while [ $# -gt 0 ]; do
	case $1 in
	display-message) echo "$3"; shift 3 ;;
	capture-pane)
		asked="$asked $4"
		[ -f $d/hangs.$4 ] && { echo "$asked" >>$d/log; exec /bin/sleep 5; }
		[ -f $d/screen.$4 ] || { echo "$asked" >>$d/log; echo "can't find pane: $4" >&2; exit 1; }
		while IFS= read -r line; do printf '%s\n' "$line"; done <$d/screen.$4
		shift 4 ;;
	*) shift ;;
	esac
done
echo "$asked" >>$d/log
"#;

#[test]
fn sweep_run() {
    let path = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../contracts/v1/collector/sweep-run.json"
    );
    let source = fs::read_to_string(path).unwrap();
    let file = json::parse(&source);
    // The file's own rules, which the product's reader finds in its own text.
    let start = source.find("\"rules\": ").unwrap() + "\"rules\": ".len();
    let end = source.find("\"cases\":").unwrap();
    let rules = screen::load(source[start..end].trim().trim_end_matches(',').as_bytes()).unwrap();
    assert!(!file["cases"].list().is_empty());
    for (number, case) in file["cases"].list().iter().enumerate() {
        let name = case["name"].text();
        let dir = std::env::temp_dir().join(format!("hd-capture-{}-{number}", std::process::id()));
        fs::create_dir(&dir).unwrap();
        let write = |file: &str, content: &str| fs::write(dir.join(file), content).unwrap();
        write("listing", case["listing"].text());
        write("stderr", case["stderr"].text());
        write("log", "");
        for (id, screen) in case["screens"].object() {
            write(&format!("screen.{id}"), screen.text());
        }
        if let Some(hangs) = case.object().get("hangs") {
            for id in hangs.list() {
                write(&format!("hangs.{}", id.text()), "");
            }
        }
        let fake = dir.join("tmux");
        if !case.object().get("noTmux").is_some_and(Json::flag) {
            let script = FAKE
                .replace("{dir}", dir.to_str().unwrap())
                .replace("{exit}", &case["exit"].number().to_string());
            write("tmux", &script);
            fs::set_permissions(&fake, fs::Permissions::from_mode(0o700)).unwrap();
        }
        let rows: Vec<String> = case["rows"]
            .list()
            .iter()
            .map(|r| r.text().into())
            .collect();
        let want = &case["want"];
        let tmux = Tmux {
            program: fake.as_os_str(),
            socket: None,
        };
        // Go asks tmux nothing for no rows, which is its caller's part here.
        let taken = (!rows.is_empty()).then(|| {
            take(
                &tmux,
                &rules.rules,
                |_, _| rows.clone(),
                Instant::now() + Duration::from_secs(30),
            )
        });
        let panes = match &taken {
            Some(Ok(taken)) => {
                assert_eq!(want["problem"].text(), "", "{name}");
                assert_eq!(taken.capture_detail, want["captureDetail"].text(), "{name}");
                Some(&taken.panes)
            }
            Some(Err(refused)) => {
                assert_eq!(refused.problem, want["problem"].text(), "{name}");
                assert_eq!(refused.no_server, want["noServer"].flag(), "{name}");
                None
            }
            None => None,
        };
        let want = want["panes"].object();
        match panes {
            None => assert!(want.is_empty(), "{name}"),
            Some(panes) => {
                assert!(panes.keys().eq(want.keys()), "{name}: {panes:?}");
                for (id, got) in panes {
                    let want = &want[id];
                    let pair = |v: &Json| (v.list()[0].text().into(), v.list()[1].text().into());
                    assert_eq!(
                        (&got.pane.state[..], &got.pane.rule[..], &got.pane.hash[..]),
                        (
                            want["state"].text(),
                            want["rule"].text(),
                            want["hash"].text()
                        ),
                        "{name}: {id}"
                    );
                    assert_eq!(got.agy, pair(&want["agy"]), "{name}: {id}");
                    assert_eq!(got.codex, pair(&want["codex"]), "{name}: {id}");
                }
            }
        }
        let log = fs::read_to_string(dir.join("log")).unwrap();
        let calls: Vec<&str> = case["calls"].list().iter().map(Json::text).collect();
        assert_eq!(
            log.trim_end_matches('\n'),
            calls.join("\n"),
            "{name}: what tmux was asked"
        );
        fs::remove_dir_all(&dir).unwrap();
    }
}
