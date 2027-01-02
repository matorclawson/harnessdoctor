//! Read-only conversion of retained session transitions. Never repair a source.
use super::*;
use base64::{engine::general_purpose::STANDARD, Engine};
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, VecDeque};

fn crc32c(bytes: &[u8]) -> u32 {
    let mut c = !0u32;
    for b in bytes {
        c ^= u32::from(*b);
        for _ in 0..8 {
            c = (c >> 1) ^ if c & 1 == 1 { 0x82f63b78 } else { 0 }
        }
    }
    !c
}
fn frames(source: impl Read) -> ResultHD<(VecDeque<Value>, u64)> {
    scan(source, |_, _, _| Ok(()))
}
fn scan(
    mut source: impl Read,
    mut visit: impl FnMut(&str, u64, Value) -> ResultHD<()>,
) -> ResultHD<(VecDeque<Value>, u64)> {
    let mut header = [0u8; 20];
    let mut states = BTreeMap::new();
    let mut events = VecDeque::new();
    let mut count = 0;
    let mut repo_next = None;
    let mut next = None;
    while source.read(&mut header[..1])? != 0 {
        source.read_exact(&mut header[1..])?;
        let field = |i| u32::from_be_bytes(header[i..i + 4].try_into().unwrap());
        if !matches!(&header[..8], b"DOST0001" | b"DOST0002") || crc32c(&header[..16]) != field(16)
        {
            return Err("bad journal header".into());
        }
        let n = field(8) as usize;
        if !(1..=4 << 20).contains(&n) {
            return Err("bad journal frame size".into());
        }
        let mut body = vec![0; n];
        source.read_exact(&mut body)?;
        if crc32c(&body) != field(12) {
            return Err("journal checksum mismatch".into());
        }
        let entry: Value = serde_json::from_slice(&body)?;
        let r = &entry["Record"];
        if r["Topic"] == "repository-observations" {
            let offset = r["Offset"].as_u64().ok_or("missing repository offset")?;
            if repo_next.is_some_and(|n| n != offset) || r["Number"] != 0 || r["Key"] != "workspace"
            {
                return Err("invalid repository frame".into());
            }
            repo_next = Some(offset.checked_add(1).ok_or("invalid offset")?);
            let record: Value = serde_json::from_slice(
                &STANDARD.decode(r["Value"].as_str().ok_or("missing repository board")?)?,
            )?;
            if !record["Board"].is_object() {
                return Err("invalid board".into());
            }
            visit("repo", offset, record)?;
        }
        if r["Topic"] != "seat-observations" {
            continue;
        }
        let offset = r["Offset"].as_u64().ok_or("missing offset")?;
        if next.is_some_and(|n| n != offset) || r["Number"] != 0 {
            return Err("noncontiguous observations".into());
        }
        next = Some(offset.checked_add(1).ok_or("invalid offset")?);
        let seat: Value = serde_json::from_slice(
            &STANDARD.decode(r["Value"].as_str().ok_or("missing observation")?)?,
        )?;
        let id = seat["ID"].as_str().ok_or("missing session ID")?;
        let state = seat["State"].as_str().ok_or("missing state")?;
        if id.is_empty() || state.is_empty() || r["Key"] != id || !seat["At"].is_i64() {
            return Err("invalid observation".into());
        }
        if seat.get("_source").is_some() {
            return Err("reserved source marker".into());
        }
        visit("seat", offset, seat.clone())?;
        count += 1;
        if states.insert(id.to_owned(), state.to_owned()).as_deref() == Some(state) {
            continue;
        }
        if events.len() == 512 {
            events.pop_front();
        }
        events.push_back(json!({"at":seat["At"],"id":id,"state":state,"rule":seat["Rule"].as_str(),"legacyOffset":offset}));
    }
    if count == 0 {
        return Err("no retained session observations".into());
    }
    Ok((events, count))
}
pub fn import(from: &Path, to: &Path) -> ResultHD<()> {
    let _guard = lock(to)?;
    if to.try_exists()? {
        return Err("destination exists".into());
    }
    let (events, count) = frames(io::BufReader::new(fs::File::open(from)?))?;
    let p = json!({"version":2,"previous":{},"events":events,"cursor":0});
    let data = json!({"sha256":format!("{:x}",Sha256::digest(p.to_string())),"payload":p});
    atomic(to, &serde_json::to_vec(&data)?)?;
    println!(
        "{}",
        json!({"observations":count,"retainedTransitions":events.len()})
    );
    Ok(())
}
#[cfg(test)]
mod tests {
    use super::*;
    const SOURCE: &[u8] = include_bytes!("../../../../tests/legacy.v1");
    #[test]
    fn go_fixture() {
        let (changes, n) = frames(SOURCE).unwrap();
        assert_eq!(n, 4);
        assert_eq!(changes.len(), 3);
        assert_eq!(changes[1]["state"], "waiting-for-approval");
    }
    #[test]
    fn torn_and_corrupt() {
        assert!(frames(&SOURCE[..SOURCE.len() - 1]).is_err());
        let mut v = SOURCE.to_vec();
        v[72] ^= 1;
        assert!(frames(&v[..]).is_err());
    }
}

/// Import a stopped telemetry journal. Compare the actual reopened records before publication.
pub fn native(from: &Path, to: &Path) -> ResultHD<()> {
    use hd_journal::Log;
    use std::os::unix::fs::DirBuilderExt;
    let _guard = lock(to)?;
    let parent = to
        .parent()
        .filter(|p| !p.as_os_str().is_empty())
        .unwrap_or(Path::new("."));
    if to.try_exists()? {
        return Err("destination exists".into());
    }
    let mut file = fs::File::open(from)?;
    file.try_lock()?;
    let before = file.metadata()?;
    let stage = to.with_added_extension(format!("staging-{}", std::process::id()));
    fs::DirBuilder::new().mode(0o700).create(&stage)?;
    let result = (|| -> ResultHD<()> {
        let mut log = Log::open(&stage, "seat-observations", |_, _| Ok(()))?;
        let mut first = None;
        let mut last = None;
        let mut batch = Vec::new();
        let mut bytes = 0;
        let mut hash = Sha256::new();
        let fingerprint = |h: &mut Sha256, row: &Value| {
            let data = row.to_string();
            h.update((data.len() as u64).to_be_bytes());
            h.update(data.as_bytes())
        };
        let (_, count) = scan(io::BufReader::new(&mut file), |kind, offset, row| {
            if kind == "repo" {
                last = Some((offset, row));
                return Ok(());
            }
            first.get_or_insert(offset);
            // Go could store ConfigEmail, and earlier senders may have attached extra data.
            let mut safe = facts::subset(
                &row,
                &[
                    "ID",
                    "Name",
                    "CLI",
                    "Host",
                    "State",
                    "Rule",
                    "Hash",
                    "Since",
                    "Activity",
                    "At",
                    "ProcessCount",
                    "CPUTimeMS",
                    "Window",
                    "Repeats",
                    "PID",
                    "Config",
                    "Started",
                    "Resets",
                ],
            );
            if row["Usage"].is_object() {
                safe["Usage"] = facts::subset(
                    &row["Usage"],
                    &[
                        "Tokens",
                        "At",
                        "Latency",
                        "TurnStart",
                        "Offset",
                        "File",
                        "Model",
                        "Effort",
                        "Version",
                        "ModelAt",
                        "ModelSince",
                        "ModelOpen",
                    ],
                );
            }
            if row["Mail"].is_object() {
                safe["Mail"] = facts::subset(&row["Mail"], &["Unread", "Pending", "Oldest"]);
            }
            let row = safe;
            fingerprint(&mut hash, &row);
            bytes += row.to_string().len();
            batch.push(row);
            if batch.len() >= 128 || bytes >= 524288 {
                log.append(&batch)?;
                batch.clear();
                bytes = 0
            }
            Ok(())
        })?;
        if !batch.is_empty() {
            log.append(&batch)?
        }
        drop(log);
        let mut actual = Sha256::new();
        let reopened = Log::open(&stage, "seat-observations", |_, row| {
            fingerprint(&mut actual, &row);
            Ok(())
        })?;
        if reopened.next() != count || reopened.base() != 0 || actual.finalize() != hash.finalize()
        {
            return Err("observation verification failed".into());
        }
        drop(reopened);
        let mut changes = vec![];
        if let Some((_, frame)) = &last {
            let board = &frame["Board"];
            if !board["History"].is_null() && !board["History"].is_array() {
                return Err("invalid repository history".into());
            }
            for item in board["History"].as_array().into_iter().flatten() {
                if !item.is_object() || !item["At"].is_i64() {
                    return Err("invalid repository change".into());
                }
                changes.push(facts::subset(
                    item,
                    &["At", "Repo", "Detail", "RepoID", "Device"],
                ));
            }
            let path = stage.join("repositories");
            let row = json!({"version":board["Version"].as_u64().unwrap_or(0),"changes":changes});
            let mut repos = Log::open(&path, "repository-changes", |_, _| Ok(()))?;
            repos.append(std::slice::from_ref(&row))?;
            drop(repos);
            let check = Log::open(&path, "repository-changes", |_, _| Ok(()))?;
            if check.next() != 1 || check.reader().row(0)? != row {
                return Err("repository verification failed".into());
            }
        }
        let after = from.metadata()?;
        use std::os::unix::fs::MetadataExt;
        if before.ino() != after.ino()
            || before.dev() != after.dev()
            || before.modified()? != after.modified()?
            || before.len() != after.len()
            || to.try_exists()?
        {
            return Err("source or destination changed".into());
        }
        let report = json!({"legacyStart":first,"observations":count,"repositoryOffset":last.map(|v|v.0),"repositoryChanges":changes.len(),"cursor":count,"verified":true});
        atomic(&stage.join("import.json"), &serde_json::to_vec(&report)?)?;
        fs::rename(&stage, to)?;
        fs::File::open(parent)?.sync_all()?;
        println!("{report}");
        Ok(())
    })();
    if result.is_err() {
        let _ = fs::remove_dir_all(&stage);
    }
    result
}
