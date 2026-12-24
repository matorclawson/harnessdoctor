//! Which files `agy::contents` will read, and how much of a long one.

use std::fs;
use std::os::unix::fs::{symlink, MetadataExt};
use std::path::PathBuf;
use std::process::Command;

use harnessdoctor_census::agy::contents;

fn folder(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!("hd-agy-{name}-{}", std::process::id()));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(&dir).unwrap();
    dir
}

#[test]
fn only_a_regular_file_the_account_owns_is_read() {
    let dir = folder("own");
    let log = dir.join("cli-1.log");
    fs::write(&log, b"a line\n").unwrap();
    let account = fs::metadata(&log).unwrap().uid();

    let read = contents(&log, account).unwrap();
    assert_eq!(read.text, b"a line\n");
    assert_eq!(read.modified, fs::metadata(&log).unwrap().mtime());

    assert!(contents(&log, account.wrapping_add(1)).is_none());
    let link = dir.join("link.log");
    symlink(&log, &link).unwrap();
    assert!(contents(&link, account).is_none());
    assert!(contents(&dir, account).is_none());
    assert!(contents(&dir.join("missing.log"), account).is_none());
    // Opening a pipe nothing writes to must not wait.
    let pipe = dir.join("pipe.log");
    assert!(Command::new("mkfifo")
        .arg(&pipe)
        .status()
        .unwrap()
        .success());
    assert!(contents(&pipe, account).is_none());
    fs::remove_dir_all(dir).unwrap();
}

#[test]
fn a_long_log_is_read_at_its_start_and_its_end() {
    const PART: usize = 256 << 10;
    let dir = folder("long");
    let log = dir.join("cli-2.log");
    let account = {
        fs::write(&log, [b'a'; 2 * PART]).unwrap();
        fs::metadata(&log).unwrap().uid()
    };
    assert_eq!(contents(&log, account).unwrap().text, [b'a'; 2 * PART]);

    let mut long = vec![b'a'; PART];
    long.extend([b'b'; 10]);
    long.extend(vec![b'c'; PART]);
    fs::write(&log, &long).unwrap();
    let text = contents(&log, account).unwrap().text;
    assert_eq!(text.len(), 2 * PART);
    assert_eq!(text, [vec![b'a'; PART], vec![b'c'; PART]].concat());
    fs::remove_dir_all(dir).unwrap();
}
