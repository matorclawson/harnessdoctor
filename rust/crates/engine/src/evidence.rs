//! Keep transcript text local. Only return categorical evidence to the API.
use super::*;
use hd_watch::tier2;
use std::{
    collections::{HashMap, HashSet},
    io::{Seek, SeekFrom},
};
fn bounded_tail(path: &Path, limit: u64) -> Option<Vec<u8>> {
    if !fs::metadata(path).ok()?.is_file() {
        return None;
    }
    let mut f = fs::File::open(path).ok()?;
    let n = f.metadata().ok()?.len();
    f.seek(SeekFrom::Start(n.saturating_sub(limit + 1))).ok()?;
    let mut bytes = vec![];
    f.take(limit + 1).read_to_end(&mut bytes).ok()?;
    if n > limit {
        let end = bytes.iter().position(|b| *b == 10)?;
        bytes.drain(..=end);
    }
    Some(bytes)
}
pub fn offline(cfg: &Value) -> HashMap<String, (i64, &'static str)> {
    let mut records = HashMap::new();
    if let Some(data) = cfg["offlineLog"]
        .as_str()
        .filter(|p| !p.is_empty())
        .and_then(|p| bounded_tail(Path::new(p), 1 << 20))
    {
        for line in String::from_utf8_lossy(&data).lines() {
            let mut f = line.split_whitespace();
            let (Some(id), Some(at)) = (f.next(), f.next()) else {
                continue;
            };
            let Ok(t) =
                time::OffsetDateTime::parse(at, &time::format_description::well_known::Rfc3339)
            else {
                continue;
            };
            let rule = match f.next().unwrap_or("").split_once(':').map(|p| p.0) {
                Some("lever") => "offline.closeout",
                Some("auto") => "offline.idle",
                _ => "offline.shutdown",
            };
            records.insert(id.into(), (t.unix_timestamp(), rule));
        }
    }
    records
}
#[cfg(target_os = "linux")]
fn close_wait() -> Option<HashSet<String>> {
    use rustix::net::{self as net, sockopt};
    let fd = net::socket(
        net::AddressFamily::NETLINK,
        net::SocketType::RAW,
        Some(net::netlink::SOCK_DIAG),
    )
    .ok()?;
    sockopt::set_socket_timeout(&fd, sockopt::Timeout::Recv, Some(Duration::from_millis(60)))
        .ok()?;
    let mut targets = HashSet::new();
    let end = Instant::now() + Duration::from_millis(150);
    for family in [2u8, 10] {
        // nlmsghdr followed by inet_diag_req_v2. Request only TCP_CLOSE_WAIT.
        let mut req = [0u8; 72];
        req[..4].copy_from_slice(&72u32.to_ne_bytes());
        req[4..6].copy_from_slice(&20u16.to_ne_bytes());
        req[6..8].copy_from_slice(&0x301u16.to_ne_bytes());
        req[8..12].copy_from_slice(&(family as u32).to_ne_bytes());
        req[16] = family;
        req[17] = 6;
        req[20..24].copy_from_slice(&(1u32 << 8).to_ne_bytes());
        net::send(&fd, &req, net::SendFlags::empty()).ok()?;
        let mut buf = vec![0u8; 65536];
        'dump: loop {
            if Instant::now() >= end {
                return None;
            }
            let (_, n) = net::recv(&fd, &mut buf[..], net::RecvFlags::TRUNC).ok()?;
            if parse_diag(buf.get(..n)?, family, &mut targets)? {
                break 'dump;
            }
        }
    }
    Some(targets)
}
#[cfg(target_os = "linux")]
fn parse_diag(mut left: &[u8], family: u8, targets: &mut HashSet<String>) -> Option<bool> {
    if left.is_empty() {
        return None;
    }
    while !left.is_empty() {
        let read = |start| {
            Some(u32::from_ne_bytes(
                left.get(start..start + 4)?.try_into().ok()?,
            ))
        };
        let len = read(0)? as usize;
        if len < 16
            || len > left.len()
            || read(8)? != family as u32
            || u16::from_ne_bytes(left[6..8].try_into().ok()?) & 16 != 0
        {
            return None;
        }
        match u16::from_ne_bytes(left[4..6].try_into().ok()?) {
            3 if len == 16 || read(16)? == 0 => return Some(true),
            20 if len >= 88 && left[16] == family && left[17] == 8 => {
                targets.insert(format!("socket:[{}]", read(84)?));
            }
            _ => return None,
        }
        left = left.get((len + 3) & !3..)?;
    }

    Some(false)
}
#[cfg(all(test, target_os = "linux"))]
#[test]
fn diag_frames() {
    let mut b = [0u8; 104];
    let mut out = HashSet::new();
    b[..4].copy_from_slice(&88u32.to_ne_bytes());
    b[4..6].copy_from_slice(&20u16.to_ne_bytes());
    b[8..12].copy_from_slice(&2u32.to_ne_bytes());
    b[16] = 2;
    b[17] = 8;
    b[84..88].copy_from_slice(&123u32.to_ne_bytes());
    b[88..92].copy_from_slice(&16u32.to_ne_bytes());
    b[92..94].copy_from_slice(&3u16.to_ne_bytes());
    b[96..100].copy_from_slice(&2u32.to_ne_bytes());
    assert_eq!(parse_diag(&b, 2, &mut out), Some(true));
    assert!(out.contains("socket:[123]"));
    assert_eq!(parse_diag(&b[..87], 2, &mut out), None);
    assert_eq!(parse_diag(&b, 10, &mut out), None);
    b[6..8].copy_from_slice(&16u16.to_ne_bytes());
    assert_eq!(parse_diag(&b, 2, &mut out), None);
}
#[cfg(all(test, target_os = "linux"))]
#[test]
#[ignore = "requires a gate with NETLINK_SOCK_DIAG"]
fn diag_live_socket() {
    use std::os::fd::AsRawFd;
    use std::os::unix::fs::MetadataExt;
    let server = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let peer = std::net::TcpStream::connect(server.local_addr().unwrap()).unwrap();
    let (mut stream, _) = server.accept().unwrap();
    drop(peer);
    assert_eq!(stream.read(&mut [0u8; 1]).unwrap(), 0);
    let inode = fs::metadata(format!("/proc/self/fd/{}", stream.as_raw_fd()))
        .unwrap()
        .ino();
    let s = close_wait().expect("requires SOCK_DIAG");
    assert!(s.contains(&format!("socket:[{inode}]")));
    eprintln!("SOCK_DIAG identified live CLOSE_WAIT fixture");
}
fn replies(path: &Path) -> Vec<String> {
    let Some(bytes) = bounded_tail(path, 256 << 10) else {
        return vec![];
    };
    let mut turns = vec![];
    for line in bytes.split(|b| *b == 10).rev() {
        let Ok(v) = serde_json::from_slice::<Value>(line) else {
            continue;
        };
        let text = if v["type"] == "assistant" && v["isSidechain"] != true {
            v["message"]["content"]
                .as_array()
                .into_iter()
                .flatten()
                .filter_map(|r| r["text"].as_str())
                .collect::<Vec<_>>()
                .join(" ")
        } else if v["type"] == "event_msg" && v["payload"]["type"] == "agent_message" {
            v["payload"]["message"].as_str().unwrap_or("").to_owned()
        } else {
            continue;
        };
        if text.split_whitespace().count() >= 8 {
            turns.push(text)
        }
        if turns.len() == 3 {
            break;
        }
    }
    turns.reverse();
    turns
}
#[derive(Default)]
struct Sample {
    at: i64,
    head: String,
    hash: String,
    offset: u64,
    reads: u32,
    unchanged: i64,
    rule: Option<&'static str>,
}
#[derive(Default)]
pub struct Watch {
    samples: HashMap<String, Sample>,
}
impl Watch {
    pub fn inspect(
        &mut self,
        b: &mut Value,
        logs: &HashMap<String, (PathBuf, harnessdoctor_census::usage::Usage, i64)>,
        pids: &HashMap<String, Vec<i64>>,
    ) {
        #[cfg(target_os = "linux")]
        let mut sockets = None;
        for row in b["sessions"].as_array_mut().unwrap() {
            let id = row["ID"].as_str().unwrap().to_owned();
            if !matches!(row["State"].as_str(), Some("working" | "looping")) {
                self.samples.remove(&id);
                continue;
            }
            let s = self.samples.entry(id.clone()).or_default();
            if now() - s.at >= 30 {
                let mut turns = vec![];
                let mut flat = None;
                if let Some((path, u, _)) = logs.get(&id) {
                    let size = u.offset as u64;
                    flat = Some(s.at > 0 && s.offset == size);
                    s.offset = size;
                    turns = replies(path);
                }
                let hash = row["Hash"].as_str().unwrap_or("");
                let suspect = flat == Some(true) && !hash.is_empty() && s.hash == hash;
                s.hash = hash.into();
                let mut n = 0;
                let mut observed = false;
                if suspect {
                    #[cfg(target_os = "macos")]
                    if let Some(ids) = pids.get(&id).filter(|p| !p.is_empty()) {
                        if let Some(count) =
                            hd_darwin::close_wait(ids, Instant::now() + Duration::from_millis(300))
                        {
                            observed = true;
                            n = u32::try_from(count).unwrap_or(u32::MAX)
                        }
                    }
                    #[cfg(target_os = "linux")]
                    {
                        if let Some(targets) = sockets.get_or_insert_with(close_wait) {
                            observed = true;
                            for pid in pids.get(&id).into_iter().flatten() {
                                for fd in fs::read_dir(format!("/proc/{pid}/fd"))
                                    .into_iter()
                                    .flatten()
                                    .flatten()
                                {
                                    if fs::read_link(fd.path()).is_ok_and(|p| {
                                        targets.contains(p.to_string_lossy().as_ref())
                                    }) {
                                        n += 1
                                    }
                                }
                            }
                        }
                    }
                }
                let head = row["Head"].as_str().unwrap_or("").to_string();
                if s.at == 0 || s.head != head || flat == Some(false) {
                    s.unchanged = now();
                    s.reads = 0
                }
                s.reads = if n == 0 { 0 } else { s.reads + 1 };
                let old = tier2::Truth {
                    head: s.head.clone(),
                    ..Default::default()
                };
                let current = tier2::Truth {
                    head: head.clone(),
                    ..Default::default()
                };
                let verdict = tier2::classify(&tier2::Input {
                    turns: &turns,
                    writes: &[],
                    now: &current,
                    before: &old,
                    active_ticks: ((now() - s.unchanged).max(0) / 10).min(29) as u32,
                    log_flat: flat,
                    dead_conns: observed.then_some(n),
                    dead_conn_reads: s.reads,
                });
                s.rule = verdict.map(|v| {
                    if v.blocker.contains("connection") {
                        "watch.closed-socket"
                    } else {
                        "watch.repeated-replies"
                    }
                });
                s.head = head;
                s.at = now();
            }
            if let Some(rule) = s.rule {
                row["State"] = json!("looping");
                row["Rule"] = json!(rule)
            }
        }
    }
}
pub fn closed(
    records: &HashMap<String, (i64, &'static str)>,
    id: &str,
    name: &str,
    state: &str,
    activity: i64,
) -> Option<(i64, &'static str)> {
    let &(at, rule) = records.get(id).or_else(|| records.get(name))?;
    (state == "no-runner" && at > 0 && activity <= at).then_some((at, rule))
}
#[test]
fn offline_contract() {
    let path = env::temp_dir().join(format!(
        "ac.zeo.harnessdoctor.closed-{}",
        std::process::id()
    ));
    for c in serde_json::from_str::<Vec<Value>>(include_str!(
        "../../../../contracts/v1/collector/offline.json"
    ))
    .unwrap()
    {
        let data = c["log"]
            .as_array()
            .unwrap()
            .iter()
            .map(|v| v.as_str().unwrap())
            .collect::<Vec<_>>()
            .join("\n");
        fs::write(&path, data).unwrap();
        let records = offline(&json!({"offlineLog":path}));
        let status = closed(
            &records,
            c["seat"].as_str().unwrap(),
            "",
            c["state"].as_str().unwrap(),
            c["activity"].as_i64().unwrap_or(0),
        );
        let actual = match status {
            Some((at, rule)) => json!({"state":"offline","rule":rule,"since":at}),
            None => json!({"state":c["state"],"rule":c["rule"],"since":0}),
        };
        assert_eq!(actual, c["want"]);
    }
    fs::remove_file(path).unwrap();
}
