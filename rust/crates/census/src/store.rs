//! Replacing an inventory under its lock: the port of `editInventory` in
//! `onboarding.go`. The cases are `contracts/v1/collector/edit-inventory.json`.
//!
//! The lock is the `flock` Go takes on the same file, so the two programs hold
//! each other off.

use std::ffi::OsString;
use std::fs::{self, DirBuilder, File, OpenOptions, Permissions};
use std::io::{self, Write};
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt, PermissionsExt};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};

use crate::discovery::Found;
use crate::record::{add_rows, Refused};

/// What an inventory that is not there yet starts as.
pub const EMPTY: &[u8] = b"{\"sessions\":[],\"staleSeconds\":300,\"contextFraction\":0.85,\"loopSamples\":6,\"alertSeconds\":120}\n";

/// Why an inventory was not edited.
#[derive(Debug)]
pub enum Failed<E> {
    /// The file or its lock.
    File(io::Error),
    /// The edit itself.
    Edit(E),
}

impl<E> From<io::Error> for Failed<E> {
    fn from(e: io::Error) -> Self {
        Failed::File(e)
    }
}

/// Gives `edit` the inventory at `path` and replaces it with what comes back,
/// on its own filesystem. Where nothing comes back it is left as it is, or
/// started empty where there was none.
pub fn edit_inventory<E>(
    path: &Path,
    edit: impl FnOnce(&[u8]) -> Result<Option<Vec<u8>>, E>,
) -> Result<(), Failed<E>> {
    let dir = match path.parent() {
        Some(dir) if !dir.as_os_str().is_empty() => dir,
        _ => Path::new("."),
    };
    DirBuilder::new().recursive(true).mode(0o700).create(dir)?;
    let mut name = OsString::from(path);
    name.push(".lock");
    // Held until this returns.
    let lock = OpenOptions::new()
        .read(true)
        .write(true)
        .create(true)
        .truncate(false)
        .mode(0o600)
        .open(name)?;
    lock.lock()?;
    let (source, missing) = match fs::read(path) {
        Ok(b) => (b, false),
        Err(e) if e.kind() == io::ErrorKind::NotFound => (EMPTY.to_vec(), true),
        Err(e) => return Err(e.into()),
    };
    // A shared inventory keeps its permissions, so its reader can still read it.
    let mode = fs::metadata(path).map_or(0o600, |m| m.permissions().mode() & 0o777);
    let next = match edit(&source).map_err(Failed::Edit)? {
        Some(next) => next,
        None if missing => source,
        None => return Ok(()),
    };
    let (temporary, mut file) = temporary(dir)?;
    let written = write(&mut file, mode, &next).and_then(|()| {
        drop(file);
        fs::rename(&temporary, path)
    });
    if written.is_err() {
        // The first failure is the one to report.
        let _ = fs::remove_file(&temporary);
    }
    Ok(written?)
}

/// Records what discovery found, as `discoverSessions` does.
pub fn record(path: &Path, found: &Found) -> Result<(), Failed<Refused>> {
    edit_inventory(path, |source| add_rows(source, found))
}

/// A new file in `dir` that no one else has open.
fn temporary(dir: &Path) -> io::Result<(PathBuf, File)> {
    static NEXT: AtomicU64 = AtomicU64::new(0);
    loop {
        let n = NEXT.fetch_add(1, Ordering::Relaxed);
        let path = dir.join(format!(".sessions-{}-{n}", std::process::id()));
        match OpenOptions::new()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(&path)
        {
            // One left by an earlier process of this number.
            Err(e) if e.kind() == io::ErrorKind::AlreadyExists => {}
            opened => return opened.map(|file| (path, file)),
        }
    }
}

fn write(file: &mut File, mode: u32, next: &[u8]) -> io::Result<()> {
    file.set_permissions(Permissions::from_mode(mode))?;
    file.write_all(next)?;
    file.sync_all()
}
