//! Harnessdoctor adapter over the supplied native Dostoevsky engine.
//! The engine exclusively owns framing, locks, recovery, sync and retention.
use dostoevsky_core::{
    node::{config_from_json, Context, Message, Node, Partition},
    publish_batch::Publication,
};
use serde_json::{json, Value};
use std::{
    collections::BTreeMap,
    fs::{self, File},
    io,
    path::Path,
    sync::Arc,
};
#[cfg(test)]
use std::{fs::OpenOptions, io::Write};
use time::OffsetDateTime;
#[derive(Clone)]
pub struct Reader(Arc<Node>, Partition);
impl Reader {
    pub fn end(&self) -> io::Result<u64> {
        Ok(self
            .0
            .retained_range(&self.1)
            .map_err(io::Error::other)?
            .end as u64)
    }
    pub fn base(&self) -> io::Result<u64> {
        Ok(self
            .0
            .retained_range(&self.1)
            .map_err(io::Error::other)?
            .start as u64)
    }
    pub fn row(&self, n: u64) -> io::Result<Value> {
        let rec = self
            .0
            .read(&Context::background(), &self.1, n as i64, false)
            .map_err(io::Error::other)?;
        Ok(serde_json::from_slice(rec.value.get().unwrap_or_default())?)
    }
    pub fn offset(&self, group: &str) -> io::Result<u64> {
        self.0
            .position(&Context::background(), &self.1, group)
            .map(|p| p.next as u64)
            .map_err(io::Error::other)
    }
    pub fn commit(&self, group: &str, next: u64) -> io::Result<()> {
        let old = self.offset(group)?;
        if old == next {
            return Ok(());
        }
        self.0
            .commit_batch(
                &Context::background(),
                &self.1,
                group,
                old as i64,
                next as i64,
                None,
            )
            .map_err(io::Error::other)
    }
}
struct Lease(Arc<Node>);
impl Drop for Lease {
    fn drop(&mut self) {
        let _ = self.0.close();
    }
}
pub struct Log {
    _lease: Arc<Lease>,
    segmented: bool,
    node: Arc<Node>,
    part: Partition,
    dir: File,
    base: u64,
    next: u64,
    rewritten: u64,
    oldest: i64,
}
impl Log {
    pub fn segmented(path: &Path, topics: &[String]) -> io::Result<BTreeMap<String, Self>> {
        fs::create_dir_all(path)?;
        let path = path.canonicalize()?;
        if !path.join("journal.v1").try_exists()? && fs::read_dir(&path)?.next().is_some() {
            return Err(io::Error::other("foreign directory"));
        }
        let map: BTreeMap<_, _> = topics.iter().map(|k| (k, 1)).collect();
        let cfg = config_from_json(&serde_json::to_vec(
            &json!({"Node":"hd-rust","Nodes":["hd-rust"],"Topics":map}),
        )?)
        .map_err(io::Error::other)?;
        let node = Node::open_segmented(&path, &cfg).map_err(io::Error::other)?;
        node.set_journal_cap(1 << 30).map_err(io::Error::other)?;
        let lease = Arc::new(Lease(node.clone()));
        let mut stores = BTreeMap::new();
        for topic in topics {
            let part = Partition::new(topic, 0);
            let span = node.retained_range(&part).map_err(io::Error::other)?;
            let mut log = Self {
                node: node.clone(),
                part,
                dir: File::open(&path)?,
                base: span.start as u64,
                next: span.end as u64,
                oldest: 0,
                rewritten: 0,
                segmented: true,
                _lease: lease.clone(),
            };
            if span.start < span.end {
                log.oldest = node
                    .read(&Context::background(), &log.part, span.start, false)
                    .map_err(io::Error::other)?
                    .time
                    .seconds
            }
            stores.insert(topic.clone(), log);
        }
        Ok(stores)
    }
    pub fn open(
        path: &Path,
        topic: &str,
        mut row: impl FnMut(u64, Value) -> io::Result<()>,
    ) -> io::Result<Self> {
        if path.is_file() {
            return Err(io::Error::other("expected a Dostoevsky directory. Migrate the old file with harnessdoctor storage migrate"));
        }
        fs::create_dir_all(path)?;
        let path = path.canonicalize()?;
        if !path.join("journal.v1").try_exists()? && fs::read_dir(&path)?.next().is_some() {
            return Err(io::Error::other("refusing nonempty foreign store"));
        }
        let cfg = config_from_json(&serde_json::to_vec(
            &json!({"Node":"hd-rust","Nodes":["hd-rust"],"Topics":{(topic):1}}),
        )?)
        .map_err(io::Error::other)?;
        let node = Node::open(&path, &cfg).map_err(io::Error::other)?;
        let part = Partition::new(topic, 0);
        let range = node.retained_range(&part).map_err(io::Error::other)?;
        let mut log = Self {
            _lease: Arc::new(Lease(node.clone())),
            segmented: false,
            dir: File::open(path)?,
            node,
            part,
            base: range.start as u64,
            next: range.end as u64,
            rewritten: 0,
            oldest: 0,
        };
        for i in range {
            let r = log
                .node
                .read(&Context::background(), &log.part, i, false)
                .map_err(io::Error::other)?;
            if log.oldest == 0 {
                log.oldest = r.time.seconds;
            }
            row(
                i as u64,
                serde_json::from_slice(r.value.get().unwrap_or_default())?,
            )?;
        }
        Ok(log)
    }
    pub fn is_segmented(&self) -> bool {
        self.segmented
    }
    pub fn reader(&self) -> Reader {
        Reader(self.node.clone(), self.part.clone())
    }
    pub fn base(&self) -> u64 {
        self.base
    }
    pub fn next(&self) -> u64 {
        self.next
    }
    pub fn bytes(&self) -> io::Result<u64> {
        Ok(self.node.journal_size() as u64)
    }
    pub fn trim(&mut self, limit: u64, age: u64, ceiling: u64) -> io::Result<()> {
        if self.segmented {
            // Shared cap. Only drop a prefix whose projection is recoverable.
            let end = ceiling.min(self.next);
            if end <= self.base {
                return Ok(());
            }
            let ctx = Context::background();
            let size = self.bytes()?;
            let pressure =
                size >= 768 << 20 && (self.rewritten == 0 || size >= self.rewritten + (16 << 20));
            let cutoff = OffsetDateTime::now_utc().unix_timestamp() - age as i64;
            if !pressure && self.oldest >= cutoff {
                return Ok(());
            }
            let mut low = self.base;
            let mut high = end;
            while low < high {
                let mid = low + (high - low) / 2;
                let t = self
                    .node
                    .read(&ctx, &self.part, mid as i64, false)
                    .map_err(io::Error::other)?
                    .time
                    .seconds;
                if t < cutoff {
                    low = mid + 1
                } else {
                    high = mid
                }
            }
            if pressure {
                low = low.max(self.base + (end - self.base).div_ceil(4));
            }
            if low > self.base {
                self.node
                    .retain(&ctx, &BTreeMap::from([(self.part.clone(), low as i64)]))
                    .map_err(io::Error::other)?;
                self.base = low;
                self.oldest = if low == self.next {
                    0
                } else {
                    self.node
                        .read(&ctx, &self.part, low as i64, false)
                        .map_err(io::Error::other)?
                        .time
                        .seconds
                };
                self.rewritten = self.bytes()?;
            }
            return Ok(());
        }
        let size = self.bytes()?;
        let now = OffsetDateTime::now_utc().unix_timestamp();
        let Some(target) = plan(
            size,
            limit,
            self.rewritten,
            now.saturating_sub(self.oldest).max(0) as u64,
            age,
        ) else {
            return Ok(());
        };
        let high = ceiling.min(self.next);
        if high <= self.base {
            return Ok(());
        }
        let mut floor = self.base;
        let ctx = Context::background();
        let mut upper = high;
        // Find the byte boundary with the native location index. The time
        // check is a soft retention bound when wall time moves backwards.
        while floor < upper {
            let mid = floor + (upper - floor) / 2;
            let at = self
                .node
                .journal_byte_at(&self.part, mid as i64)
                .map_err(io::Error::other)? as u64;
            if size.saturating_sub(at) > target
                || now.saturating_sub(
                    self.node
                        .read(&ctx, &self.part, mid as i64, false)
                        .map_err(io::Error::other)?
                        .time
                        .seconds,
                ) > age as i64
            {
                floor = mid + 1
            } else {
                upper = mid
            }
        }
        if floor > self.base {
            self.node
                .retain(&ctx, &BTreeMap::from([(self.part.clone(), floor as i64)]))
                .map_err(io::Error::other)?;
            self.base = floor;
            self.oldest = if floor == self.next {
                0
            } else {
                self.node
                    .read(&ctx, &self.part, floor as i64, false)
                    .map_err(io::Error::other)?
                    .time
                    .seconds
            };
            self.rewritten = self.bytes()?;
        }
        Ok(())
    }
    pub fn append(&mut self, rows: &[Value]) -> io::Result<()> {
        self.append_checked(rows, None).map(|_| ())
    }
    pub fn enqueue(&mut self, rows: &[Value], limit: u64) -> io::Result<bool> {
        let disk = rustix::fs::fstatvfs(&self.dir)?;
        self.append_checked(
            rows,
            Some((limit, disk.f_bavail.saturating_mul(disk.f_frsize))),
        )
    }
    fn append_checked(&mut self, rows: &[Value], budget: Option<(u64, u64)>) -> io::Result<bool> {
        let mut items = Vec::with_capacity(rows.len());
        let mut extra = 0;
        for v in rows {
            let data = serde_json::to_vec(v)?;
            let key = v["ID"].as_str().unwrap_or("event").to_string();
            extra += data.len() as u64 * 2 + 512 + key.len() as u64 * 6;
            items.push(Publication {
                topic: self.part.topic.clone(),
                message: Message {
                    key,
                    value: Some(data),
                    id: String::new(),
                },
            });
        }
        if let Some((limit, free)) = budget {
            let projected = self.bytes()?.saturating_add(extra);
            if extra > limit
                || projected.saturating_mul(2) > physical(limit)
                || free.saturating_sub(extra).saturating_sub(projected) < 64 << 20
            {
                return Ok(false);
            }
        }
        for batch in items.chunks(1024) {
            let records = self
                .node
                .publish_batch(&Context::background(), batch)
                .map_err(io::Error::other)?;
            if self.oldest == 0 {
                self.oldest = records[0].time.seconds;
            }
            self.next = records.last().unwrap().offset as u64 + 1;
        }
        Ok(true)
    }
}
#[test]
fn recover() -> io::Result<()> {
    let p = std::env::temp_dir().join(format!("hdjournal-{}", std::process::id()));
    let mut l = Log::open(&p, "test", |_, _| Ok(()))?;
    l.append(&[json!({"ID":"a"}), json!({"ID":"b"})])?;
    assert!(Log::open(&p, "test", |_, _| Ok(())).is_err());
    drop(l);
    OpenOptions::new()
        .append(true)
        .open(p.join("journal.v1"))?
        .write_all(b"DOST0")?;
    let l = Log::open(&p, "test", |_, v| {
        assert!(v["ID"].is_string());
        Ok(())
    })?;
    assert_eq!(l.next(), 2);
    fs::remove_dir_all(p)
}

fn plan(size: u64, limit: u64, rewritten: u64, oldest: u64, age: u64) -> Option<u64> {
    if size > limit && size.saturating_sub(rewritten) >= limit / 4 {
        Some(limit - limit / 4)
    } else if oldest > age.saturating_add(age / 10) {
        Some(limit)
    } else {
        None
    }
}
#[test]
fn retention_contract() {
    let cases: Vec<Value> = serde_json::from_str(include_str!(
        "../../../../contracts/v1/server/retention.json"
    ))
    .unwrap();
    for c in cases {
        let n = |k: &str| c[k].as_u64().unwrap_or_default();
        let actual = plan(
            n("size"),
            n("limit"),
            n("rewritten"),
            n("oldestHours"),
            n("ageHours"),
        );
        assert_eq!(actual, c["target"].as_u64());
        assert_eq!(actual.is_some(), c["due"] == true)
    }
}
#[test]
fn retain_only_acknowledged() -> io::Result<()> {
    let path = std::env::temp_dir().join(format!("hd-trim-{}", std::process::id()));
    let mut l = Log::open(&path, "queue", |_, _| Ok(()))?;
    l.append(&[json!(1), json!(2), json!(3)])?;
    l.trim(1, 100, 2)?;
    drop(l);
    let mut rows = vec![];
    let l = Log::open(&path, "queue", |i, v| {
        rows.push((i, v));
        Ok(())
    })?;
    assert_eq!(l.next(), 3);
    assert_eq!(rows, vec![(2, json!(3))]);
    fs::remove_dir_all(path)
}

fn physical(limit: u64) -> u64 {
    limit.saturating_mul(4).saturating_add(8 << 20)
}

#[test]
fn outbox_retention_contract() -> io::Result<()> {
    let cases: Vec<Value> = serde_json::from_str(include_str!(
        "../../../../contracts/v1/collector/outbox-retention.json"
    ))?;
    for (i, c) in cases.iter().enumerate() {
        let n = |k: &str| c[k].as_u64().unwrap_or_default();
        let path = std::env::temp_dir().join(format!("hd-budget-{}-{i}", std::process::id()));
        let mut l = Log::open(&path, "outbox", |_, _| Ok(()))?;
        let limit = if c["limit"] == "tiny" { 1 } else { 64 << 20 };
        if n("physical_factor") > 0 {
            assert_eq!(
                physical(limit),
                n("physical_factor") * limit + n("physical_overhead_bytes")
            )
        }
        let mut refused = 0;
        for (count, free) in [
            (n("puts"), u64::MAX),
            (n("pressedPuts"), 1),
            (n("putsAfter"), u64::MAX),
        ] {
            for _ in 0..count {
                if !l.append_checked(&[json!({"Session":{"ID":"s"}})], Some((limit, free)))? {
                    refused += 1;
                }
            }
            if c["age"] == "tiny" {
                l.oldest = 1;
                l.trim(limit, 1, 0)?;
            }
        }
        let first = n("acknowledged");
        l.trim(1, 1, first)?;
        drop(l);
        let mut held = 0;
        let l = Log::open(&path, "outbox", |_, _| {
            held += 1;
            Ok(())
        })?;
        let w = &c["want"];
        assert_eq!(l.base(), w["first"]);
        assert_eq!(held, w["held"]);
        assert_eq!(refused, w["refused"].as_u64().unwrap_or(0));
        assert_eq!(l.next() - first, held);
        assert_eq!(
            n("puts") + n("pressedPuts") + n("putsAfter") - refused - l.next(),
            w["dropped"]
        );
        assert_eq!(l.bytes()? > physical(limit), w["over"]);
        fs::remove_dir_all(path)?;
    }
    Ok(())
}

/// Offline integrity check. Never repair from this path.
pub fn inspect(path: &Path) -> io::Result<Value> {
    let path = path.canonicalize()?;
    if !path.join("journal.v1").is_file() {
        return Err(io::Error::other("missing journal.v1"));
    }
    let (r, ok) = dostoevsky_core::repair::inspect_journal(&path);
    ok.map_err(io::Error::other)?;
    if r.good_bytes != r.size {
        return Err(io::Error::other(format!(
            "damaged journal at byte {}",
            r.good_bytes
        )));
    }
    Ok(
        json!({"engine":"dostoevsky-core","path":path,"bytes":r.size,"verifiedBytes":r.good_bytes,"frames":r.frames,"damage":r.damage}),
    )
}
