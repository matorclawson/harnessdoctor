use std::collections::{HashMap, HashSet};
use std::fs::{self, File, OpenOptions};
use std::io::{Read, Seek, SeekFrom, Write};
use std::os::unix::fs::{DirBuilderExt, MetadataExt, OpenOptionsExt};
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use dostoevsky_memory::vault18::{Next, Stream, Vault};

use crate::frames::{self, Stop};
use crate::sha256;

pub const STREAM_ID: &str = "hd-shadow-b64";
/// The most a stream may hold: 32 MiB, the library's own ceiling.
pub const QUOTA: u64 = 32 << 20;
/// The most bytes of one batch: the stream takes at most 300000, and each frame
/// adds four for its length.
pub const BATCH_BYTES: usize = 250_000;
/// Bytes read from the journal in one step.
const CHUNK: u64 = 8 << 20;
/// Hashes of frames read, kept to skip a frame seen again after the journal was
/// rewritten. Equal payloads are one frame: the collector gives every record its
/// own offset, and a repeated frame of any other kind says nothing new.
const SEEN_MAX: usize = 4_000_000;

pub struct Config {
    pub journal: PathBuf,
    pub state: PathBuf,
    pub batch: usize,
    pub idle_flush: Duration,
    pub metrics_every: Duration,
    pub parity_every: Duration,
}

#[derive(Default, Clone, Debug)]
pub struct Metrics {
    pub offered_records: u64,
    pub offered_batches: u64,
    pub partial_batches: u64,
    pub persisted_batches: u64,
    pub queue_drops: u64,
    /// Frames too large for any batch, each one counted as a drop.
    pub oversize_frames: u64,
    /// Why batches were dropped, with how many.
    pub drop_reasons: std::collections::BTreeMap<String, u64>,
    pub bad_frames: u64,
    pub rewrites: u64,
    pub journal_missing_polls: u64,
    pub parity_checks: u64,
    pub parity_verified_batches: u64,
    pub reopen_parity_errors: u64,
    pub unconfirmed_batches: u64,
    pub disk_quota_high_water_bytes: u64,
    pub append_us: Vec<u64>,
    pub rss_kib_max: u64,
}

pub fn now_secs() -> u64 {
    SystemTime::now().duration_since(UNIX_EPOCH).map_or(0, |d| d.as_secs())
}

/// `2026-12-22T04:30:00Z` for Unix seconds.
pub fn iso(secs: u64) -> String {
    let (days, rem) = ((secs / 86400) as i64, secs % 86400);
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z.rem_euclid(146_097);
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = doy - (153 * mp + 2) / 5 + 1;
    let m = if mp < 10 { mp + 3 } else { mp - 9 };
    let y = yoe + era * 400 + i64::from(m <= 2);
    format!(
        "{y:04}-{m:02}-{d:02}T{:02}:{:02}:{:02}Z",
        rem / 3600,
        rem % 3600 / 60,
        rem % 60
    )
}

pub fn quote(s: &str) -> String {
    let mut o = String::from("\"");
    for c in s.chars() {
        match c {
            '"' => o.push_str("\\\""),
            '\\' => o.push_str("\\\\"),
            '\n' => o.push_str("\\n"),
            c if (c as u32) < 0x20 => o.push_str(&format!("\\u{:04x}", c as u32)),
            c => o.push(c),
        }
    }
    o.push('"');
    o
}

fn percentile(sorted: &[u64], p: f64) -> u64 {
    if sorted.is_empty() {
        return 0;
    }
    sorted[((sorted.len() as f64 - 1.0) * p).round() as usize]
}

fn dir_bytes(dir: &Path) -> u64 {
    let mut total = 0;
    if let Ok(rd) = fs::read_dir(dir) {
        for e in rd.flatten() {
            match e.metadata() {
                Ok(m) if m.is_dir() => total += dir_bytes(&e.path()),
                Ok(m) => total += m.len(),
                Err(_) => {}
            }
        }
    }
    total
}

/// A batch as it is stored: each frame's payload, length first.
pub fn pack(frames: &[Vec<u8>]) -> Vec<u8> {
    let mut b = Vec::new();
    for f in frames {
        b.extend_from_slice(&(f.len() as u32).to_be_bytes());
        b.extend_from_slice(f);
    }
    b
}

pub struct Shadow {
    cfg: Config,
    vault: Vault,
    master: Vec<u8>,
    stream: Option<Stream>,
    /// Bytes of the journal that are mirrored: the start of the first frame not
    /// in a persisted batch.
    offset: u64,
    ident: Option<u64>,
    /// Frames read and not yet in a batch, with where each ends in the journal.
    buf: Vec<(Vec<u8>, u64)>,
    last_flush: Instant,
    ledger: HashMap<u64, String>,
    ledger_file: File,
    seen: HashSet<String>,
    pub m: Metrics,
    /// Journal size at the last look, for the queue lag.
    pub journal_len: u64,
    last_metrics: Instant,
    last_parity: Instant,
    /// Where a bad frame was last counted, so that one is not counted every look.
    bad_at: Option<u64>,
}

fn read_or_make_key(path: &Path) -> std::io::Result<Vec<u8>> {
    if let Ok(k) = fs::read(path) {
        if k.len() == 32 {
            return Ok(k);
        }
    }
    let mut k = vec![0u8; 32];
    File::open("/dev/urandom")?.read_exact(&mut k)?;
    let mut f = OpenOptions::new().write(true).create(true).truncate(true).mode(0o600).open(path)?;
    f.write_all(&k)?;
    f.sync_all()?;
    Ok(k)
}

impl Shadow {
    pub fn open(cfg: Config) -> Result<Shadow, String> {
        let io = |e: std::io::Error| e.to_string();
        fs::DirBuilder::new().recursive(true).mode(0o700).create(&cfg.state).map_err(io)?;
        let master = read_or_make_key(&cfg.state.join("master.key")).map_err(io)?;
        let vault = Vault::open(&cfg.state.join("vault")).map_err(io)?;
        let stream = vault.stream(STREAM_ID, &master, false, QUOTA).map_err(io)?;
        let ledger_path = cfg.state.join("ledger.ndjson");
        let mut ledger = HashMap::new();
        if let Ok(text) = fs::read_to_string(&ledger_path) {
            for l in text.lines() {
                let mut f = l.split(' ');
                if let (Some(s), Some(h)) = (f.next().and_then(|s| s.parse().ok()), f.next()) {
                    ledger.insert(s, h.to_string());
                }
            }
        }
        let ledger_file = OpenOptions::new().create(true).append(true).mode(0o600).open(ledger_path).map_err(io)?;
        // The cursor names the file it counts in, so that a journal replaced while
        // this was stopped is read from its start.
        let cursor = fs::read_to_string(cfg.state.join("cursor")).unwrap_or_default();
        let mut cursor = cursor.split_whitespace().map(|t| t.parse::<u64>().ok());
        let offset = cursor.next().flatten().unwrap_or(0);
        let ident = cursor.next().flatten();
        let offset = if ident.is_some() { offset } else { 0 };
        let now = Instant::now();
        Ok(Shadow {
            cfg,
            vault,
            master,
            stream: Some(stream),
            offset,
            ident,
            buf: Vec::new(),
            last_flush: now,
            ledger,
            ledger_file,
            seen: HashSet::new(),
            m: Metrics::default(),
            journal_len: 0,
            last_metrics: now,
            last_parity: now,
            bad_at: None,
        })
    }

    fn save_cursor(&self) {
        let tmp = self.cfg.state.join("cursor.tmp");
        let ident = self.ident.map_or(String::new(), |i| format!(" {i}"));
        if fs::write(&tmp, format!("{}{ident}\n", self.offset)).is_ok() {
            let _ = fs::rename(tmp, self.cfg.state.join("cursor"));
        }
    }

    /// Reads what the journal has gained, and mirrors full batches. Returns
    /// whether anything was read.
    pub fn poll_journal(&mut self) -> bool {
        // Read only: no lock is taken, so the collector is never made to wait.
        let Ok(mut f) = OpenOptions::new().read(true).open(self.cfg.journal.join("journal.v1")) else {
            self.m.journal_missing_polls += 1;
            return false;
        };
        let Ok(meta) = f.metadata() else { return false };
        self.journal_len = meta.len();
        let ident = meta.ino();
        if self.ident.is_some_and(|i| i != ident) || meta.len() < self.offset + self.buffered_bytes() {
            // Replaced or cut: read it again from its start, skipping what was mirrored.
            // Frames still waiting go first: they are already marked as seen, so the
            // second reading would pass over them, and the new journal may not hold them.
            self.m.rewrites += 1;
            self.flush(true);
            self.offset = 0;
            self.ident = Some(ident);
            self.save_cursor();
        }
        self.ident = Some(ident);
        if meta.len() <= self.offset + self.buffered_bytes() {
            return false;
        }
        let from = self.offset + self.buffered_bytes();
        let want = (meta.len() - from).min(CHUNK) as usize;
        let mut bytes = vec![0u8; want];
        if f.seek(SeekFrom::Start(from)).is_err() || f.read_exact(&mut bytes).is_err() {
            return false;
        }
        let (ranges, used, stop) = frames::parse(&bytes);
        for r in ranges {
            let end = from + (r.end as u64);
            let payload = bytes[r].to_vec();
            if self.seen.len() >= SEEN_MAX {
                self.seen.clear();
            }
            if self.seen.insert(sha256::hex(&payload)) {
                self.buf.push((payload, end));
            } else {
                // Already mirrored: move past it without sending it again.
                if self.buf.is_empty() {
                    self.offset = end;
                }
            }
        }
        if let Stop::Bad(_) = stop {
            if self.bad_at != Some(from + used as u64) {
                self.m.bad_frames += 1;
                self.bad_at = Some(from + used as u64);
            }
        }
        self.flush(false);
        true
    }

    fn buffered_bytes(&self) -> u64 {
        match (self.buf.first(), self.buf.last()) {
            (Some(_), Some(last)) => last.1 - self.offset,
            _ => 0,
        }
    }

    /// Mirrors full batches; with `all`, the partial one too. A batch is full at
    /// `batch` frames or at `BATCH_BYTES`.
    pub fn flush(&mut self, all: bool) {
        loop {
            // A frame that no batch can hold is dropped and counted, not retried.
            while self.buf.first().is_some_and(|f| f.0.len() + 4 > BATCH_BYTES) {
                let (_, end) = self.buf.remove(0);
                self.m.oversize_frames += 1;
                self.m.queue_drops += 1;
                *self.m.drop_reasons.entry("frame larger than a batch".into()).or_insert(0) += 1;
                self.offset = end;
                self.save_cursor();
            }
            let (mut n, mut bytes) = (0, 0);
            while n < self.buf.len() && n < self.cfg.batch && bytes + self.buf[n].0.len() + 4 <= BATCH_BYTES {
                bytes += self.buf[n].0.len() + 4;
                n += 1;
            }
            let full = n >= self.cfg.batch || (n < self.buf.len() && n > 0);
            if n == 0 || !(full || all) {
                break;
            }
            let taken: Vec<(Vec<u8>, u64)> = self.buf.drain(..n).collect();
            let end = taken.last().map_or(self.offset, |t| t.1);
            let data = pack(&taken.iter().map(|t| t.0.clone()).collect::<Vec<_>>());
            self.m.offered_records += n as u64;
            self.m.offered_batches += 1;
            if n < self.cfg.batch {
                self.m.partial_batches += 1;
            }
            let t = Instant::now();
            let r = match self.stream.as_mut() {
                Some(s) => s.append_many(&data).and_then(|seq| s.ack(seq).map(|()| seq)),
                None => Err(std::io::Error::other("the stream is closed")),
            };
            self.m.append_us.push(t.elapsed().as_micros() as u64);
            if self.m.append_us.len() > 200_000 {
                self.m.append_us.drain(..100_000);
            }
            match r {
                Ok(seq) => {
                    self.m.persisted_batches += 1;
                    self.m.unconfirmed_batches += 1;
                    let h = sha256::hex(&data);
                    let _ = writeln!(self.ledger_file, "{seq} {h}");
                    let _ = self.ledger_file.sync_data();
                    self.ledger.insert(seq, h);
                }
                Err(e) => {
                    self.m.queue_drops += 1;
                    let why: String = e.to_string().chars().take(80).collect();
                    *self.m.drop_reasons.entry(why).or_insert(0) += 1;
                }
            }
            // A batch that could not be kept is dropped, not retried for ever.
            self.offset = end;
            self.save_cursor();
        }
        self.last_flush = Instant::now();
    }

    /// Reopens the stream and replays it, checking each batch against the digest
    /// written when it was appended.
    pub fn verify(&mut self) -> Result<(), String> {
        self.stream = None;
        let s = self
            .vault
            .stream(STREAM_ID, &self.master, false, QUOTA)
            .map_err(|e| e.to_string())?;
        let mut after = 0;
        loop {
            match s.poll(after).map_err(|e| e.to_string())? {
                Next::Empty => break,
                Next::Gap(_, to) => after = to,
                Next::Batch(data) => {
                    after += 1;
                    self.m.parity_verified_batches += 1;
                    if self.ledger.get(&after).is_none_or(|h| *h != sha256::hex(&data)) {
                        self.m.reopen_parity_errors += 1;
                    }
                }
            }
        }
        self.m.parity_checks += 1;
        self.m.unconfirmed_batches = 0;
        self.stream = Some(s);
        Ok(())
    }

    fn rss_kib() -> u64 {
        std::process::Command::new("ps")
            .args(["-o", "rss=", "-p", &std::process::id().to_string()])
            .output()
            .ok()
            .and_then(|o| String::from_utf8_lossy(&o.stdout).trim().parse().ok())
            .unwrap_or(0)
    }

    /// Each collection kept for the life of the run, with its length and capacity.
    pub fn retained(&self) -> [(&'static str, usize, usize); 4] {
        [
            ("seen", self.seen.len(), self.seen.capacity()),
            ("ledger", self.ledger.len(), self.ledger.capacity()),
            ("append_us", self.m.append_us.len(), self.m.append_us.capacity()),
            ("buf", self.buf.len(), self.buf.capacity()),
        ]
    }

    pub fn receipt(&self, started: u64) -> String {
        let mut us = self.m.append_us.clone();
        us.sort_unstable();
        let m = &self.m;
        let reasons = format!(
            "{{{}}}",
            m.drop_reasons
                .iter()
                .map(|(k, v)| format!("{}:{v}", quote(k)))
                .collect::<Vec<_>>()
                .join(",")
        );
        format!(
            "{{\"schema\":\"hd.shadow.receipt.v1\",\"started\":{},\"at\":{},\"at_iso\":{},\"offered_batches\":{},\"persisted_batches\":{},\"queue_drops\":{},\"oversize_frames\":{},\"drop_reasons\":{},\"go_p99_us_before_vs_during\":{{\"before\":null,\"during\":null,\"note\":\"not measured: no collector latency source is defined\"}},\"reopen_parity_errors\":{},\"disk_quota_high_water_bytes\":{},\"offered_records\":{},\"partial_batches\":{},\"unconfirmed_batches\":{},\"parity_checks\":{},\"parity_verified_batches\":{},\"bad_frames\":{},\"rewrites\":{},\"journal_bytes\":{},\"mirrored_bytes\":{},\"queue_lag_bytes\":{},\"append_us\":{{\"p50\":{},\"p99\":{},\"max\":{}}},\"rss_kib_max\":{}}}\n",
            started,
            now_secs(),
            quote(&iso(now_secs())),
            m.offered_batches,
            m.persisted_batches,
            m.queue_drops,
            m.oversize_frames,
            reasons,
            m.reopen_parity_errors,
            m.disk_quota_high_water_bytes,
            m.offered_records,
            m.partial_batches,
            m.unconfirmed_batches,
            m.parity_checks,
            m.parity_verified_batches,
            m.bad_frames,
            m.rewrites,
            self.journal_len,
            self.offset,
            self.journal_len.saturating_sub(self.offset),
            percentile(&us, 0.5),
            percentile(&us, 0.99),
            us.last().copied().unwrap_or(0),
            m.rss_kib_max,
        )
    }

    /// Timers: idle flush, the minute's receipt, the parity check.
    pub fn tick(&mut self, started: u64) {
        if !self.buf.is_empty() && self.last_flush.elapsed() >= self.cfg.idle_flush {
            self.flush(true);
        }
        if self.last_parity.elapsed() >= self.cfg.parity_every {
            if self.verify().is_err() {
                self.m.reopen_parity_errors += 1;
            }
            self.last_parity = Instant::now();
        }
        if self.last_metrics.elapsed() >= self.cfg.metrics_every {
            self.write_receipt(started);
        }
    }

    pub fn write_receipt(&mut self, started: u64) {
        self.m.rss_kib_max = self.m.rss_kib_max.max(Self::rss_kib());
        self.m.disk_quota_high_water_bytes = self
            .m
            .disk_quota_high_water_bytes
            .max(dir_bytes(&self.cfg.state.join("vault")));
        let r = self.receipt(started);
        let tmp = self.cfg.state.join("receipt.tmp");
        if fs::write(&tmp, &r).is_ok() {
            let _ = fs::rename(tmp, self.cfg.state.join("receipt.json"));
        }
        if let Ok(mut f) = OpenOptions::new()
            .create(true)
            .append(true)
            .mode(0o600)
            .open(self.cfg.state.join("metrics.ndjson"))
        {
            let _ = f.write_all(r.as_bytes());
        }
        self.last_metrics = Instant::now();
    }
}
