//! `contracts/v1/collector/held.json`: the held-times file. The Go program runs
//! the same file.

mod json;

use harnessdoctor_census::held::{load, save};
use std::os::unix::fs::PermissionsExt;

#[test]
fn held() {
    let cases = format!(
        "{}/../../../contracts/v1/collector/held.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&cases).unwrap_or_else(|e| panic!("{cases}: {e}"));
    let dir = std::env::temp_dir().join(format!("hd-held-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).unwrap();
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let path = dir.join("held.json");
        let _ = std::fs::remove_file(&path);
        if !matches!(case["file"], json::Json::Null) {
            std::fs::write(&path, case["file"].text()).unwrap();
        }
        save(&path, &load(&path)).unwrap();
        assert_eq!(
            std::fs::read_to_string(&path).unwrap(),
            case["want"].text(),
            "{name}"
        );
        if matches!(case["file"], json::Json::Null) {
            let mode = std::fs::metadata(&path).unwrap().permissions().mode();
            assert_eq!(mode & 0o777, 0o600, "{name}");
        }
    }
    assert_eq!(
        std::fs::read_dir(&dir).unwrap().count(),
        1,
        "a file was left"
    );
    std::fs::remove_dir_all(&dir).unwrap();
}
