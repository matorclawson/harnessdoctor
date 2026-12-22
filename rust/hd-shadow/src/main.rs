//! `hd-shadow --journal DIR --state DIR [--batch 64] [--duration SECS]`: see the
//! library. Writes `start.json`, `metrics.ndjson` and `receipt.json` in the state
//! directory, and stops when a file named `STOP` appears there.

use std::path::PathBuf;
use std::time::Duration;

use hd_shadow::shadow::{iso, now_secs, quote, Config, Shadow};
use hd_shadow::sha256;

const USAGE: &str = "usage: hd-shadow --journal DIR --state DIR [--batch 64] [--duration SECS] [--parity-every SECS] [--metrics-every SECS] [--poll-ms MS]";

fn main() {
    let mut a = std::env::args().skip(1);
    let (mut journal, mut state) = (None, None);
    let (mut batch, mut duration, mut parity, mut every, mut poll) = (64usize, None, 600u64, 60u64, 250u64);
    while let Some(f) = a.next() {
        let mut v = || a.next().unwrap_or_default();
        match f.as_str() {
            "--journal" => journal = Some(PathBuf::from(v())),
            "--state" => state = Some(PathBuf::from(v())),
            "--batch" => batch = v().parse().unwrap_or(0),
            "--duration" => duration = v().parse::<u64>().ok(),
            "--parity-every" => parity = v().parse().unwrap_or(0),
            "--metrics-every" => every = v().parse().unwrap_or(0),
            "--poll-ms" => poll = v().parse().unwrap_or(0),
            _ => fail(&format!("unknown option {f}")),
        }
    }
    let (Some(journal), Some(state)) = (journal, state) else {
        fail("--journal and --state are needed")
    };
    if batch == 0 || parity == 0 || every == 0 || poll == 0 || batch > 4096 {
        fail("a number is not valid");
    }
    // The state directory is the only place written to: refuse a state directory
    // that is, or holds, the journal.
    if journal.starts_with(&state) || state.starts_with(&journal) {
        fail("--state and --journal must be apart");
    }
    let started = now_secs();
    let exe = std::env::current_exe().ok();
    let exe_hash = exe
        .as_ref()
        .and_then(|p| std::fs::read(p).ok())
        .map(|b| sha256::hex(&b))
        .unwrap_or_default();
    let mut s = match Shadow::open(Config {
        journal: journal.clone(),
        state: state.clone(),
        batch,
        idle_flush: Duration::from_secs(5),
        metrics_every: Duration::from_secs(every),
        parity_every: Duration::from_secs(parity),
    }) {
        Ok(s) => s,
        Err(e) => fail(&e),
    };
    let start = format!(
        "{{\"schema\":\"hd.shadow.start.v1\",\"started\":{started},\"started_iso\":{},\"binary\":{},\"binary_sha256\":{},\"journal\":{},\"state\":{},\"batch\":{batch},\"stream\":{},\"pid\":{}}}\n",
        quote(&iso(started)),
        quote(&exe.map(|p| p.display().to_string()).unwrap_or_default()),
        quote(&exe_hash),
        quote(&journal.display().to_string()),
        quote(&state.display().to_string()),
        quote(hd_shadow::shadow::STREAM_ID),
        std::process::id()
    );
    let _ = std::fs::write(state.join("start.json"), start);
    let end = duration.map(|d| started + d);
    loop {
        if !s.poll_journal() {
            std::thread::sleep(Duration::from_millis(poll));
        }
        s.tick(started);
        if state.join("STOP").exists() || end.is_some_and(|e| now_secs() >= e) {
            break;
        }
    }
    s.flush(true);
    if s.verify().is_err() {
        // Counted: a replay that could not run is not a clean one.
        s.m.reopen_parity_errors += 1;
    }
    s.write_receipt(started);
}

fn fail(why: &str) -> ! {
    eprintln!("hd-shadow: {why}\n{USAGE}");
    std::process::exit(2);
}
