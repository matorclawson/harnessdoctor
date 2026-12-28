//! An install refuses a release that lacks one of the built pages `install.go`
//! names, so that list has to be the web app's own: a page removed from the app
//! and left there refused every full install.

use std::collections::BTreeSet;
use std::fs;
use std::path::PathBuf;

#[test]
fn an_install_requires_the_web_apps_pages() {
    let root = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../..");
    let source = fs::read_to_string(root.join("install.go")).unwrap();
    let list = source
        .split_once("for _, route := range []string{")
        .and_then(|(_, rest)| rest.split_once('}'))
        .expect("install.go no longer names its pages this way")
        .0;
    let required: BTreeSet<String> = list
        .split(',')
        .map(|name| name.trim().trim_matches('"').to_string())
        .collect();
    let built: BTreeSet<String> = fs::read_dir(root.join("web/app"))
        .unwrap()
        .map(|entry| entry.unwrap())
        .filter(|entry| entry.path().join("page.tsx").is_file())
        .map(|entry| entry.file_name().into_string().unwrap())
        .collect();
    assert!(!built.is_empty());
    assert_eq!(required, built);
}
