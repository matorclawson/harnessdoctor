//! Per-key replay journal. One synced record per request. Periodically compact live records.
use super::*;
use std::collections::{HashMap, VecDeque};
use std::os::unix::fs::OpenOptionsExt;
#[derive(Default)]
pub(super) struct Window {
    live: HashMap<[u8; 16], i64>,
    order: VecDeque<(i64, [u8; 16])>,
    records: usize,
    poisoned: bool,
    path: PathBuf,
}
fn parse(id: &str) -> Option<[u8; 16]> {
    if id.len() != 32 || !id.is_ascii() {
        return None;
    }
    let mut key = [0; 16];
    for (i, v) in key.iter_mut().enumerate() {
        *v = u8::from_str_radix(&id[2 * i..2 * i + 2], 16).ok()?
    }
    Some(key)
}
impl Window {
    pub(super) fn open(folder: &Path, pk: &str) -> ResultHD<Self> {
        let old = folder.join(format!("{pk}.nonces"));
        let path = folder.join(format!("{pk}.replay"));
        let mut w = Self {
            path,
            ..Self::default()
        };
        let at = now();
        if old.try_exists()? {
            let entries: BTreeMap<String, i64> = serde_json::from_slice(&fs::read(old)?)?;
            for (id, t) in entries {
                if t >= at - 120 {
                    w.live.insert(parse(&id).ok_or("invalid legacy nonce")?, t);
                }
            }
        }
        if w.path.try_exists()? {
            let bytes = fs::read(&w.path)?;
            if bytes.len() % 24 != 0 || bytes.len() > 24 * 16384 {
                return Err("invalid replay journal".into());
            }
            for row in bytes.chunks_exact(24) {
                let t = i64::from_le_bytes(row[..8].try_into()?);
                if t >= at - 120 {
                    w.live.insert(row[8..].try_into()?, t);
                }
                w.records += 1;
            }
        }
        w.order = w.live.iter().map(|(id, t)| (*t, *id)).collect();
        w.order.make_contiguous().sort_unstable();
        Ok(w)
    }
    pub(super) fn accept(&mut self, id: &str, at: i64) -> Result<(), u16> {
        if self.poisoned {
            return Err(503);
        }
        let key = parse(id).ok_or(401u16)?;
        while self.order.front().is_some_and(|(t, _)| *t < at - 120) {
            let (_, k) = self.order.pop_front().unwrap();
            self.live.remove(&k);
        }
        if self.live.contains_key(&key) {
            return Err(409);
        }
        if self.live.len() >= 8192 {
            return Err(429);
        }
        let mut record = [0u8; 24];
        record[..8].copy_from_slice(&at.to_le_bytes());
        record[8..].copy_from_slice(&key);
        self.poisoned = true;
        if self.records == 0 || self.records >= 16384 {
            let mut data = Vec::with_capacity((1 + self.order.len()) * 24);
            for (t, k) in &self.order {
                data.extend(t.to_le_bytes());
                data.extend(k)
            }
            data.extend(record);
            atomic(&self.path, &data).map_err(|_| 503u16)?;
            self.records = self.order.len();
        } else {
            let mut f = fs::OpenOptions::new()
                .append(true)
                .custom_flags(rustix::fs::OFlags::NOFOLLOW.bits() as i32)
                .open(&self.path)
                .map_err(|_| 503u16)?;
            if f.metadata().map_err(|_| 503u16)?.len() != 24 * self.records as u64 {
                return Err(503);
            }
            f.write_all(&record)
                .and_then(|_| f.sync_data())
                .map_err(|_| 503u16)?;
        }
        self.records += 1;
        self.live.insert(key, at);
        self.order.push_back((at, key));
        self.poisoned = false;
        Ok(())
    }
}
#[test]
fn restart_and_tail() {
    let root = env::temp_dir().join(pairing::random(8));
    fs::create_dir(&root).unwrap();
    let mut w = Window::open(&root, "key").unwrap();
    let t = now();
    let a = "ab".repeat(16);
    w.accept(&a, t).unwrap();
    w.accept(&"cd".repeat(16), t).unwrap();
    assert_eq!(fs::metadata(&w.path).unwrap().len(), 48);
    let mut w = Window::open(&root, "key").unwrap();
    assert_eq!(w.accept(&a.to_uppercase(), t), Err(409));
    w.accept(&a, t + 121).unwrap();
    fs::write(w.path, [0; 23]).unwrap();
    assert!(Window::open(&root, "key").is_err());
    fs::remove_dir_all(root).unwrap();
}
