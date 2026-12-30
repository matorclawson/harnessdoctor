//! The held-times file: what [`Holds`](crate::times::Holds) keeps across a
//! restart, read and written byte for byte as the Go collector does.

use std::collections::BTreeMap;
use std::fmt::Write as _;
use std::fs::{self, File, OpenOptions};
use std::io::{self, Write as _};
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;
use std::sync::atomic::{AtomicU64, Ordering};

use crate::json::write_text;
use crate::parse::{self, Kind, Val};
use crate::times::Held;

/// What the file at `path` holds. A file that is not there, or is damaged, holds
/// nothing: only these times are lost.
pub fn load(path: &Path) -> BTreeMap<String, Held> {
    fs::read(path)
        .ok()
        .and_then(|b| decode(&b))
        .unwrap_or_default()
}

/// `None` where Go's decoder would report an error.
fn decode(source: &[u8]) -> Option<BTreeMap<String, Held>> {
    let value = parse::parse(source)?;
    let sessions = match &value {
        Val::Null => return Some(BTreeMap::new()),
        Val::Obj(sessions) => sessions,
        _ => return None,
    };
    let mut held = BTreeMap::new();
    for (id, session) in sessions {
        if !matches!(session, Val::Obj(_) | Val::Null) {
            return None;
        }
        let v = session.view();
        if !(v.fits("State", Kind::Text)
            && v.fits("Hash", Kind::Text)
            && v.fits("Since", Kind::Whole))
        {
            return None;
        }
        held.insert(
            id.clone(),
            Held {
                state: v.text("State").to_owned(),
                hash: v.text("Hash").to_owned(),
                since: v.int("Since"),
            },
        );
    }
    Some(held)
}

fn encode(held: &BTreeMap<String, Held>) -> String {
    let mut out = String::from("{");
    for (i, (id, h)) in held.iter().enumerate() {
        if i > 0 {
            out.push(',');
        }
        write_text(&mut out, id.as_bytes());
        out.push_str(":{\"State\":");
        write_text(&mut out, h.state.as_bytes());
        out.push_str(",\"Hash\":");
        write_text(&mut out, h.hash.as_bytes());
        let _ = write!(out, ",\"Since\":{}}}", h.since);
    }
    out.push('}');
    out
}

/// Replaces the file, for this account alone, so that a reader finds the old
/// one or the new one whole.
///
/// # Errors
///
/// Where the new file cannot be written or put in place, leaving the old one;
/// or where the directory cannot then be synced.
pub fn save(path: &Path, held: &BTreeMap<String, Held>) -> io::Result<()> {
    static NEXT: AtomicU64 = AtomicU64::new(0);
    let dir = match path.parent() {
        Some(d) if !d.as_os_str().is_empty() => d,
        _ => Path::new("."),
    };
    let (temporary, mut file) = loop {
        let n = NEXT.fetch_add(1, Ordering::Relaxed);
        let name = dir.join(format!(".state-{}-{n}", std::process::id()));
        match OpenOptions::new()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(&name)
        {
            // One left by an earlier process of this number.
            Err(e) if e.kind() == io::ErrorKind::AlreadyExists => {}
            opened => break (name, opened?),
        }
    };
    let written = file
        .write_all(encode(held).as_bytes())
        .and_then(|()| file.sync_all())
        .and_then(|()| fs::rename(&temporary, path));
    if written.is_err() {
        // The first failure is the one to report.
        let _ = fs::remove_file(&temporary);
    }
    written?;
    File::open(dir)?.sync_all()
}
