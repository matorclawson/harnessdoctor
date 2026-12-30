//! `contracts/v1/collector/edit-inventory.json`, and the lock.

mod json;

use std::fs::{self, File, Permissions};
use std::os::unix::fs::PermissionsExt;
use std::path::PathBuf;
use std::sync::mpsc;
use std::thread;
use std::time::Duration;

use harnessdoctor_census::store::{edit_inventory, Failed, EMPTY};
use json::Json;

/// An empty directory of its own.
fn scratch(name: &str) -> PathBuf {
    let dir = PathBuf::from(env!("CARGO_TARGET_TMPDIR"))
        .join(format!("store-{}-{name}", std::process::id()));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(&dir).unwrap();
    dir
}

fn text(value: &Json) -> Option<&str> {
    match value {
        Json::Null => None,
        text => Some(text.text()),
    }
}

#[test]
fn edit_inventory_contract() {
    let path = format!(
        "{}/../../../contracts/v1/collector/edit-inventory.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let dir = scratch(name);
        let inventory = dir.join(case["path"].text());
        let before = text(&case["inventory"]);
        if let Some(before) = before {
            fs::write(&inventory, before).unwrap();
            let mode = u32::try_from(case["mode"].number()).unwrap();
            fs::set_permissions(&inventory, Permissions::from_mode(mode)).unwrap();
        }
        let got = edit_inventory(&inventory, |given| {
            assert_eq!(given, before.map_or(EMPTY, str::as_bytes), "{name}");
            if case["fails"].flag() {
                return Err("refused");
            }
            Ok(text(&case["next"]).map(|s| s.as_bytes().to_vec()))
        });
        assert_eq!(
            matches!(got, Err(Failed::Edit("refused"))),
            case["fails"].flag(),
            "{name}"
        );
        assert_eq!(got.is_err(), case["fails"].flag(), "{name}");
        match text(&case["want"]) {
            None => assert!(!inventory.exists(), "{name}"),
            Some(want) => {
                assert_eq!(fs::read_to_string(&inventory).unwrap(), want, "{name}");
                let mode = fs::metadata(&inventory).unwrap().permissions().mode() & 0o777;
                assert_eq!(i64::from(mode), case["wantMode"].number(), "{name}");
            }
        }
        for left in fs::read_dir(inventory.parent().unwrap()).unwrap() {
            let left = left.unwrap().file_name().into_string().unwrap();
            assert!(!left.starts_with(".sessions-"), "{name}: {left}");
        }
        fs::remove_dir_all(dir).unwrap();
    }
}

#[test]
fn an_edit_waits_for_the_lock() {
    let dir = scratch("lock");
    let inventory = dir.join("sessions.json");
    let held = File::create(dir.join("sessions.json.lock")).unwrap();
    held.lock().unwrap();
    let (done, finished) = mpsc::channel();
    let path = inventory.clone();
    let waiting = thread::spawn(move || {
        edit_inventory(&path, |_| Ok::<_, ()>(None)).unwrap();
        done.send(()).unwrap();
    });
    assert!(finished.recv_timeout(Duration::from_millis(200)).is_err());
    assert!(!inventory.exists());
    held.unlock().unwrap();
    finished.recv_timeout(Duration::from_secs(30)).unwrap();
    waiting.join().unwrap();
    assert_eq!(fs::read(&inventory).unwrap(), EMPTY);
    fs::remove_dir_all(dir).unwrap();
}
