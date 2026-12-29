//! `contracts/v1/collector/mail-counter.json`: the mail counter against a fake
//! mail client.

mod json;

use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::time::{Duration, UNIX_EPOCH};

use harnessdoctor_census::mail::Counter;
use json::Json;

#[test]
fn mail_counter() {
    let cases = fs::read_to_string(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../contracts/v1/collector/mail-counter.json"
    ))
    .unwrap();
    let root = std::env::temp_dir().join(format!("hd-mail-counter-{}", std::process::id()));
    for (n, case) in json::parse(&cases).list().iter().enumerate() {
        let name = case["name"].text();
        let dir = root.join(n.to_string());
        fs::create_dir_all(&dir).unwrap();
        let client = dir.join("client");
        fs::write(
            &client,
            "#!/bin/sh\nd=${0%/*}\necho \"$@\" >> \"$d/calls\"\ncat \"$d/stdout\"\ncat \"$d/stderr\" >&2\nexit \"$(cat \"$d/exit\")\"\n",
        )
        .unwrap();
        fs::set_permissions(&client, fs::Permissions::from_mode(0o700)).unwrap();
        let mut counter = Counter::default();
        let mut calls = String::new();
        for (i, step) in case["steps"].list().iter().enumerate() {
            let named = match step["client"].text() {
                "" => "client",
                other => other,
            };
            let mut stdout = step["stdout"].text().to_owned();
            stdout.push_str(&" ".repeat(step["pad"].number().try_into().unwrap()));
            fs::write(dir.join("stdout"), stdout).unwrap();
            fs::write(dir.join("stderr"), step["stderr"].text()).unwrap();
            fs::write(dir.join("exit"), step["exit"].number().to_string()).unwrap();
            let after = u64::try_from(step["after"].number()).unwrap();
            let at = UNIX_EPOCH + Duration::from_secs(1_767_225_600 + after);
            let seat = step["seat"].text();
            let got = counter.read(seat, dir.join(named).as_os_str(), at);
            let want = &step["want"];
            assert_eq!(got.asked, want["asked"].flag(), "{name} step {i}");
            let said = got.trouble.map_or_else(String::new, |t| t.to_string());
            assert_eq!(said, want["error"].text(), "{name} step {i}");
            let seats = &want["seats"];
            match (got.counts, *seats == Json::Null) {
                (None, true) => {}
                (Some(counts), false) => {
                    assert_eq!(counts.len(), seats.object().len(), "{name} step {i}");
                    for (mailbox, mail) in counts {
                        let want = &seats[mailbox.as_str()];
                        assert_eq!(
                            (mail.unread, mail.pending, mail.oldest),
                            (
                                want["Unread"].number(),
                                want["Pending"].number(),
                                want["Oldest"].number()
                            ),
                            "{name} step {i}"
                        );
                    }
                }
                _ => panic!("{name} step {i}: {:?}", got.counts),
            }
            // The client is run only for a mailbox name, and only as asked.
            if got.asked && named == "client" && !seat.contains(' ') {
                calls.push_str(&format!("--seat {seat} mail-counts\n"));
            }
            let ran = fs::read_to_string(dir.join("calls")).unwrap_or_default();
            assert_eq!(ran, calls, "{name} step {i}");
        }
    }
    fs::remove_dir_all(root).unwrap();
}
