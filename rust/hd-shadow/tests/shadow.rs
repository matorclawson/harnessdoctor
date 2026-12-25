use std::fs;
use std::io::Write;
use std::path::PathBuf;
use std::time::Duration;

use hd_shadow::frames;
use hd_shadow::shadow::{Config, Shadow};

fn dir(name: &str) -> PathBuf {
    let d = std::env::temp_dir().join(format!("hd-shadow-{name}-{}", std::process::id()));
    let _ = fs::remove_dir_all(&d);
    fs::create_dir_all(&d).unwrap();
    d
}

fn cfg(journal: &PathBuf, state: &PathBuf, batch: usize) -> Config {
    Config {
        journal: journal.clone(),
        state: state.clone(),
        batch,
        idle_flush: Duration::from_millis(0),
        metrics_every: Duration::from_secs(3600),
        parity_every: Duration::from_secs(3600),
    }
}

fn record(n: u32) -> Vec<u8> {
    format!("{{\"Record\":{{\"Topic\":\"obs\",\"Number\":0,\"Key\":\"seat-{n}\",\"Value\":\"AAAA\",\"ID\":\"e{n}\",\"Offset\":{n}}}}}").into_bytes()
}

fn append(journal: &PathBuf, from: u32, to: u32) {
    let mut f = fs::OpenOptions::new().create(true).append(true).open(journal.join("journal.v1")).unwrap();
    for n in from..to {
        f.write_all(&frames::encode(&record(n))).unwrap();
    }
}

#[test]
fn a_journal_is_mirrored_in_batches_of_64_and_replays_clean() {
    let (j, s) = (dir("a-j"), dir("a-s"));
    append(&j, 0, 150);
    let mut sh = Shadow::open(cfg(&j, &s.join("state"), 64)).unwrap();
    assert!(sh.poll_journal());
    // Two full batches are in; 22 frames wait for the idle flush.
    assert_eq!((sh.m.offered_batches, sh.m.persisted_batches, sh.m.partial_batches), (2, 2, 0));
    sh.tick(0);
    assert_eq!((sh.m.offered_batches, sh.m.persisted_batches, sh.m.partial_batches), (3, 3, 1));
    assert_eq!(sh.m.offered_records, 150);
    sh.verify().unwrap();
    assert_eq!((sh.m.parity_verified_batches, sh.m.reopen_parity_errors, sh.m.queue_drops), (3, 0, 0));
    // The journal was only read.
    assert_eq!(fs::read_dir(&j).unwrap().count(), 1);
}

#[test]
fn a_frame_being_written_waits_and_is_taken_when_whole() {
    let (j, s) = (dir("b-j"), dir("b-s"));
    append(&j, 0, 3);
    let whole = frames::encode(&record(3));
    let mut f = fs::OpenOptions::new().append(true).open(j.join("journal.v1")).unwrap();
    f.write_all(&whole[..whole.len() - 5]).unwrap();
    let mut sh = Shadow::open(cfg(&j, &s.join("state"), 64)).unwrap();
    sh.poll_journal();
    sh.tick(0);
    assert_eq!(sh.m.offered_records, 3);
    f.write_all(&whole[whole.len() - 5..]).unwrap();
    sh.poll_journal();
    sh.tick(0);
    assert_eq!(sh.m.offered_records, 4);
    assert_eq!(sh.m.bad_frames, 0);
}

#[test]
fn a_restart_goes_on_where_the_mirror_stopped() {
    let (j, s) = (dir("c-j"), dir("c-s"));
    let st = s.join("state");
    append(&j, 0, 64);
    {
        let mut sh = Shadow::open(cfg(&j, &st, 64)).unwrap();
        sh.poll_journal();
        assert_eq!(sh.m.persisted_batches, 1);
    }
    append(&j, 64, 128);
    let mut sh = Shadow::open(cfg(&j, &st, 64)).unwrap();
    sh.poll_journal();
    assert_eq!((sh.m.offered_records, sh.m.persisted_batches), (64, 1), "only the new frames");
    sh.verify().unwrap();
    assert_eq!((sh.m.parity_verified_batches, sh.m.reopen_parity_errors), (2, 0));
}

#[test]
fn a_replaced_journal_is_read_again_without_sending_frames_twice() {
    let (j, s) = (dir("d-j"), dir("d-s"));
    append(&j, 0, 64);
    let mut sh = Shadow::open(cfg(&j, &s.join("state"), 64)).unwrap();
    sh.poll_journal();
    // The collector compacts: a new file, holding the last 10 frames and 54 new ones.
    let mut f = fs::File::create(j.join("journal.new")).unwrap();
    for n in 54..118 {
        f.write_all(&frames::encode(&record(n))).unwrap();
    }
    fs::rename(j.join("journal.new"), j.join("journal.v1")).unwrap();
    sh.poll_journal();
    sh.tick(0);
    assert_eq!(sh.m.rewrites, 1);
    assert_eq!(sh.m.offered_records, 64 + 54);
}

#[test]
fn a_bad_frame_is_counted_once_and_stops_nothing_before_it() {
    let (j, s) = (dir("e-j"), dir("e-s"));
    append(&j, 0, 2);
    let mut f = fs::OpenOptions::new().append(true).open(j.join("journal.v1")).unwrap();
    let mut bad = frames::encode(&record(2));
    let n = bad.len();
    bad[n - 1] ^= 1;
    f.write_all(&bad).unwrap();
    let mut sh = Shadow::open(cfg(&j, &s.join("state"), 64)).unwrap();
    for _ in 0..5 {
        sh.poll_journal();
        sh.tick(0);
    }
    assert_eq!((sh.m.offered_records, sh.m.bad_frames), (2, 1));
}

#[test]
fn the_receipt_has_the_councils_tuple() {
    let (j, s) = (dir("f-j"), dir("f-s"));
    append(&j, 0, 64);
    let mut sh = Shadow::open(cfg(&j, &s.join("state"), 64)).unwrap();
    sh.poll_journal();
    sh.verify().unwrap();
    sh.write_receipt(1);
    let r = fs::read_to_string(s.join("state").join("receipt.json")).unwrap();
    for k in [
        "\"offered_batches\":1",
        "\"persisted_batches\":1",
        "\"queue_drops\":0",
        "\"go_p99_us_before_vs_during\"",
        "\"reopen_parity_errors\":0",
        "\"disk_quota_high_water_bytes\":",
    ] {
        assert!(r.contains(k), "{k} in {r}");
    }
}

fn big(n: u32, len: usize) -> Vec<u8> {
    let mut p = record(n);
    p.truncate(p.len() - 1);
    p.extend(format!(",\"Pad\":\"{}\"}}", "x".repeat(len)).into_bytes());
    p
}

#[test]
fn large_frames_make_smaller_batches_and_none_is_dropped_for_size() {
    let (j, s) = (dir("g-j"), dir("g-s"));
    let mut f = fs::File::create(j.join("journal.v1")).unwrap();
    // Five checkpoint-sized frames among small ones: 64 of them would be over 300000 bytes.
    for n in 0..64 {
        let len = if n % 13 == 0 { 62_000 } else { 100 };
        f.write_all(&frames::encode(&big(n, len))).unwrap();
    }
    let mut sh = Shadow::open(cfg(&j, &s.join("state"), 64)).unwrap();
    sh.poll_journal();
    sh.tick(0);
    assert_eq!(sh.m.offered_records, 64);
    assert!(sh.m.persisted_batches >= 2, "{:?}", sh.m);
    assert_eq!((sh.m.queue_drops, sh.m.oversize_frames), (0, 0));
    sh.verify().unwrap();
    assert_eq!(sh.m.reopen_parity_errors, 0);
}

#[test]
fn a_frame_no_batch_can_hold_is_dropped_and_counted_with_its_reason() {
    let (j, s) = (dir("h-j"), dir("h-s"));
    let mut f = fs::File::create(j.join("journal.v1")).unwrap();
    f.write_all(&frames::encode(&big(0, 100))).unwrap();
    f.write_all(&frames::encode(&big(1, 400_000))).unwrap();
    f.write_all(&frames::encode(&big(2, 100))).unwrap();
    let mut sh = Shadow::open(cfg(&j, &s.join("state"), 64)).unwrap();
    sh.poll_journal();
    sh.tick(0);
    assert_eq!((sh.m.queue_drops, sh.m.oversize_frames), (1, 1));
    assert_eq!(sh.m.offered_records, 2);
    assert_eq!(sh.m.drop_reasons.get("frame larger than a batch"), Some(&1));
    assert!(sh.receipt(0).contains("\"drop_reasons\":{\"frame larger than a batch\":1}"));
}

/// Replaces the journal with a new file, as the collector's compaction does.
fn rewrite(journal: &PathBuf, from: u32, to: u32) {
    let mut bytes = Vec::new();
    for n in from..to {
        bytes.extend_from_slice(&frames::encode(&record(n)));
    }
    let tmp = journal.join("journal.new");
    fs::write(&tmp, bytes).unwrap();
    fs::rename(tmp, journal.join("journal.v1")).unwrap();
}

#[test]
fn frames_still_waiting_when_the_journal_is_rewritten_are_mirrored() {
    let (j, s) = (dir("r-j"), dir("r-s"));
    append(&j, 0, 3);
    let mut sh = Shadow::open(cfg(&j, &s.join("state"), 64)).unwrap();
    sh.poll_journal(); // three frames read, none in a batch yet
    rewrite(&j, 0, 4);
    sh.poll_journal();
    sh.tick(0); // idle flush
    assert_eq!((sh.m.rewrites, sh.m.queue_drops), (1, 0));
    assert_eq!(sh.m.offered_records, 4, "frames mirrored out of the four written");
}

#[test]
fn frames_the_rewrite_removed_are_still_mirrored() {
    let (j, s) = (dir("s-j"), dir("s-s"));
    append(&j, 0, 3);
    let mut sh = Shadow::open(cfg(&j, &s.join("state"), 64)).unwrap();
    sh.poll_journal();
    rewrite(&j, 3, 4);
    sh.poll_journal();
    sh.tick(0);
    assert_eq!((sh.m.offered_records, sh.m.queue_drops), (4, 0));
    sh.verify().unwrap();
    assert_eq!(sh.m.reopen_parity_errors, 0);
}

#[test]
fn a_journal_replaced_while_stopped_is_read_from_its_start() {
    let (j, s) = (dir("t-j"), dir("t-s"));
    let st = s.join("state");
    append(&j, 0, 3);
    {
        let mut sh = Shadow::open(cfg(&j, &st, 64)).unwrap();
        sh.poll_journal();
        sh.tick(0);
        assert_eq!(sh.m.offered_records, 3);
    }
    // A longer file takes its place, so the saved offset still fits inside it.
    rewrite(&j, 10, 20);
    let mut sh = Shadow::open(cfg(&j, &st, 64)).unwrap();
    sh.poll_journal();
    sh.tick(0);
    assert_eq!((sh.m.offered_records, sh.m.bad_frames), (10, 0));
}

#[test]
fn a_cursor_that_names_no_file_is_not_trusted() {
    let (j, s) = (dir("u-j"), dir("u-s"));
    let st = s.join("state");
    fs::create_dir_all(&st).unwrap();
    fs::write(st.join("cursor"), "200\n").unwrap();
    append(&j, 0, 10);
    let mut sh = Shadow::open(cfg(&j, &st, 64)).unwrap();
    sh.poll_journal();
    sh.tick(0);
    assert_eq!((sh.m.offered_records, sh.m.bad_frames), (10, 0));
}

#[test]
fn a_journal_cut_below_the_waiting_frames_is_noticed() {
    let (j, s) = (dir("v-j"), dir("v-s"));
    append(&j, 0, 3);
    let mut sh = Shadow::open(cfg(&j, &s.join("state"), 64)).unwrap();
    sh.poll_journal(); // three frames read, none in a batch yet
    // The same file, cut and written again: shorter than what was read.
    fs::write(j.join("journal.v1"), frames::encode(&record(3))).unwrap();
    sh.poll_journal();
    sh.tick(0);
    assert_eq!((sh.m.rewrites, sh.m.offered_records, sh.m.bad_frames), (1, 4, 0));
}
