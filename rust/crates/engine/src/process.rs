use super::*;
use harnessdoctor_census as census;
#[cfg(not(any(target_os = "linux", target_os = "macos")))]
use harnessdoctor_census::command::bounded;
use harnessdoctor_state::{helper, live::Process};
use std::collections::{HashMap, HashSet, VecDeque};
type Stats = HashMap<i64, (bool, i64, i64)>;
#[cfg(target_os = "linux")]
pub fn snapshot(until: Instant) -> Option<(Vec<census::Process>, Stats)> {
    linux(until, None)
}
#[cfg(target_os = "linux")]
pub fn subtrees(until: Instant, roots: Vec<i64>) -> Option<(Vec<census::Process>, Stats)> {
    static CHILDREN: std::sync::OnceLock<bool> = std::sync::OnceLock::new();
    if *CHILDREN.get_or_init(|| fs::File::open("/proc/thread-self/children").is_ok()) {
        // A deadline or access error is unknown evidence, not a scan request.
        return linux(until, Some(roots));
    }
    // Avoid reconstructing a host graph when none of the requested roots exists.
    let mut live = Vec::new();
    for pid in roots {
        if Instant::now() >= until {
            return None;
        }
        if present(fs::metadata(format!("/proc/{pid}")))
            .ok()?
            .is_some()
        {
            live.push(pid)
        }
    }
    if live.is_empty() {
        return Some((Vec::new(), HashMap::new()));
    }
    let roots = live;
    // Some procfs implementations omit task/*/children. Keep the same
    // selection contract when reconstructing the graph from parent IDs.
    let (mut rows, mut stats) = snapshot(until)?;
    let mut children = HashMap::<i64, Vec<i64>>::new();
    for row in &rows {
        children.entry(row.parent).or_default().push(row.pid);
    }
    let mut pending = roots;
    let mut keep = HashSet::new();
    while let Some(pid) = pending.pop() {
        if keep.insert(pid) {
            pending.extend(children.remove(&pid).unwrap_or_default());
        }
    }
    rows.retain(|row| keep.contains(&row.pid));
    stats.retain(|pid, _| keep.contains(pid));
    Some((rows, stats))
}
#[cfg(target_os = "linux")]
fn present<T>(r: io::Result<T>) -> io::Result<Option<T>> {
    match r {
        Err(e)
            if e.kind() == io::ErrorKind::NotFound
                || e.raw_os_error() == Some(rustix::io::Errno::SRCH.raw_os_error()) =>
        {
            Ok(None)
        }
        other => other.map(Some),
    }
}
#[cfg(target_os = "linux")]
#[test]
fn disappearing_threads_are_local() {
    for e in [rustix::io::Errno::NOENT, rustix::io::Errno::SRCH] {
        assert!(present::<()>(Err(e.into())).unwrap().is_none());
    }
    assert!(present::<()>(Err(io::ErrorKind::PermissionDenied.into())).is_err());
    assert!(subtrees(
        Instant::now() + Duration::from_secs(1),
        vec![i64::MAX - 1, i64::MAX]
    )
    .unwrap()
    .0
    .is_empty());
    let own = i64::from(std::process::id());
    let (rows, _) = subtrees(Instant::now() + Duration::from_secs(3), vec![own, i64::MAX]).unwrap();
    assert!(rows.iter().any(|r| r.pid == own));
}
#[cfg(target_os = "linux")]
fn linux(until: Instant, roots: Option<Vec<i64>>) -> Option<(Vec<census::Process>, Stats)> {
    use std::os::unix::fs::MetadataExt;
    let uid = rustix::process::geteuid().as_raw();
    let hz = rustix::param::clock_ticks_per_second() as i64;
    let boot = now()
        - fs::read_to_string("/proc/uptime")
            .ok()?
            .split('.')
            .next()?
            .parse::<i64>()
            .ok()?;
    let mut rows = Vec::new();
    let mut stats = HashMap::new();
    let subtree = roots.is_some();
    let mut pending: Vec<i64> = match roots {
        Some(v) => v,
        None => fs::read_dir("/proc")
            .ok()?
            .flatten()
            .filter_map(|e| e.file_name().to_str()?.parse().ok())
            .collect(),
    };
    let mut visited = HashSet::new();
    while let Some(pid) = pending.pop() {
        if !visited.insert(pid) {
            continue;
        }
        if Instant::now() >= until || visited.len() > 65536 {
            return None;
        }
        let dir = PathBuf::from(format!("/proc/{pid}"));
        if !dir.metadata().is_ok_and(|m| m.uid() == uid) {
            continue;
        }
        if subtree {
            let Some(tasks) = present(fs::read_dir(dir.join("task"))).ok()? else {
                continue;
            };
            for task in tasks {
                let Some(t) = present(task).ok()? else {
                    continue;
                };
                let Some(data) = present(fs::read_to_string(t.path().join("children"))).ok()?
                else {
                    continue;
                };
                for child in data.split_ascii_whitespace() {
                    pending.push(child.parse().ok()?)
                }
            }
        }
        let Ok(stat) = fs::read_to_string(dir.join("stat")) else {
            continue;
        };
        let Some((name, fields)) = stat.rsplit_once(") ") else {
            continue;
        };
        let f: Vec<_> = fields.split_whitespace().take(20).collect();
        if f.len() != 20 {
            continue;
        }
        let (Ok(parent), Ok(user), Ok(sys), Ok(start)) = (
            f[1].parse(),
            f[11].parse::<i64>(),
            f[12].parse::<i64>(),
            f[19].parse::<i64>(),
        ) else {
            continue;
        };
        let mut buf = vec![];
        if let Ok(file) = fs::File::open(dir.join("cmdline")) {
            let _ = file.take(65536).read_to_end(&mut buf);
        }
        let args = buf
            .split(|b| *b == 0)
            .filter(|s| !s.is_empty())
            .map(|s| s.to_vec())
            .collect();
        let name = name
            .split_once('(')
            .map_or("", |(_, n)| n)
            .as_bytes()
            .to_vec();
        stats.insert(
            pid,
            (
                matches!(f[0], "T" | "Z" | "X" | "t"),
                (user + sys) * 1000 / hz,
                boot + start / hz,
            ),
        );
        rows.push(census::Process {
            pid,
            parent,
            name,
            args,
            foreign: false,
        });
    }
    Some((rows, stats))
}
#[cfg(not(any(target_os = "linux", target_os = "macos")))]
pub fn snapshot(until: Instant) -> Option<(Vec<census::Process>, Stats)> {
    let bytes = bounded(
        std::process::Command::new("ps").env("LC_ALL", "C").args([
            "-axww",
            "-o",
            "pid=,ppid=,uid=,state=,time=,etime=,comm=,args=",
        ]),
        until,
    )?;
    let mut rows = Vec::new();
    let mut stats = HashMap::new();
    for l in String::from_utf8_lossy(&bytes).lines() {
        let f: Vec<_> = l.split_whitespace().collect();
        if f.len() < 7 {
            continue;
        }
        if let (Ok(pid), Ok(parent), Ok(uid), Some(cpu), Some(elapsed)) = (
            f[0].parse(),
            f[1].parse(),
            f[2].parse::<u32>(),
            duration(f[4]),
            duration(f[5]),
        ) {
            if uid != rustix::process::geteuid().as_raw() {
                continue;
            }
            stats.insert(
                pid,
                (
                    f[3].starts_with(['T', 'Z', 'X', 't']),
                    cpu,
                    now() - elapsed / 1000,
                ),
            );
            rows.push(census::Process {
                pid,
                parent,
                name: f[6].rsplit('/').next()?.as_bytes().to_vec(),
                args: f[7..].iter().map(|a| a.as_bytes().to_vec()).collect(),
                foreign: false,
            });
        }
    }
    Some((rows, stats))
}
#[cfg(target_os = "macos")]
pub fn snapshot(until: Instant) -> Option<(Vec<census::Process>, Stats)> {
    darwin(until, None)
}
#[cfg(target_os = "macos")]
pub fn darwin(until: Instant, ids: Option<&[i32]>) -> Option<(Vec<census::Process>, Stats)> {
    let mut stats = HashMap::new();
    let rows = match ids {
        Some(ids) => hd_darwin::selected(until, ids),
        None => hd_darwin::snapshot(until),
    }?
    .into_iter()
    .map(|s| {
        stats.insert(s.pid, (s.stopped, s.cpu_ms, s.started));
        census::Process {
            pid: s.pid,
            parent: s.parent,
            name: s.name,
            args: s.args,
            foreign: false,
        }
    })
    .collect();
    Some((rows, stats))
}
pub struct Index<'a> {
    rows: HashMap<i64, &'a census::Process>,
    children: HashMap<i64, Vec<i64>>,
    stats: HashMap<i64, (bool, i64, i64)>,
}
#[derive(Default)]
pub struct Group {
    pub list: Vec<Process>,
    pub harness: Option<i64>,
    pub cpu: i64,
    pub started: i64,
    pub known: bool,
}
#[cfg(any(test, not(any(target_os = "linux", target_os = "macos"))))]
fn duration(text: &str) -> Option<i64> {
    let (d, hms) = text.split_once('-').unwrap_or(("0", text));
    let mut iter = hms.rsplit(':');
    let s = iter.next()?.parse::<f64>().ok()?;
    let m = iter.next()?.parse::<i64>().ok()?;
    let h = iter.next().unwrap_or("0").parse::<i64>().ok()?;
    Some(((d.parse::<i64>().ok()? * 24 + h) * 3600 + m * 60) * 1000 + (s * 1000.) as i64)
}
impl<'a> Index<'a> {
    pub fn new(ps: &'a [census::Process], stats: Stats) -> Self {
        let mut rows = HashMap::new();
        let mut children: HashMap<i64, Vec<i64>> = HashMap::new();

        for p in ps.iter().filter(|p| !p.foreign) {
            rows.insert(p.pid, p);
            children.entry(p.parent).or_default().push(p.pid)
        }
        Self {
            rows,
            children,
            stats,
        }
    }
    pub fn subtree(&self, root: i64) -> Group {
        let mut g = Group::default();
        let mut seen = HashSet::new();
        let mut q = VecDeque::from([root]);
        let mut images = vec![];
        let mut cli = "";
        g.known = self.stats.contains_key(&root);
        while let Some(pid) = q.pop_front() {
            if !seen.insert(pid) {
                continue;
            }
            let Some(p) = self.rows.get(&pid) else {
                continue;
            };
            if let Some(c) = self.children.get(&pid) {
                q.extend(c)
            }
            let stat = self.stats.get(&pid);
            if let Some((_, cpu, _)) = stat {
                g.cpu += cpu
            } else {
                g.known = false
            }
            if g.harness.is_none() {
                if let Some(name) = census::cli(p) {
                    g.harness = Some(pid);
                    cli = name;
                    g.started = stat.map_or(0, |s| s.2)
                }
            }
            let name = String::from_utf8_lossy(&p.name).to_string();
            if name.ends_with("caffeinate") {
                let path = fs::read_link(format!("/proc/{pid}/exe"))
                    .or_else(|_| fs::canonicalize(&name))
                    .unwrap_or_default();
                images.push(helper::Image {
                    pid,
                    path: path.to_string_lossy().to_string(),
                    args: p
                        .args
                        .iter()
                        .skip(1)
                        .map(|a| String::from_utf8_lossy(a).to_string())
                        .collect(),
                });
            }
            g.list.push(Process {
                pid,
                parent: p.parent,
                name,
                halted: stat.is_some_and(|s| s.0),
                helper: false,
            });
        }
        if let Some(pid) = g.harness {
            helper::mark(cli, pid, &mut g.list, &images)
        }
        g
    }
}
#[test]
fn ps_time() {
    assert_eq!(duration("1-03:01:02.10"), Some(97262100));
    assert_eq!(duration("01:30"), Some(90000));
}

#[cfg(target_os = "linux")]
#[test]
fn dirty_subtree_keeps_only_descendants() {
    let root = std::process::id() as i64;
    let mut child = std::process::Command::new("sleep")
        .arg("5")
        .spawn()
        .unwrap();
    let sample = subtrees(Instant::now() + Duration::from_secs(2), vec![root, root]);
    let _ = child.kill();
    let _ = child.wait();
    let rows = sample.unwrap().0;
    assert_eq!(rows.iter().filter(|r| r.pid == root).count(), 1);
    assert!(rows
        .iter()
        .any(|p| p.pid == child.id() as i64 && p.parent == root));
    assert!(!rows.iter().any(|r| r.pid == 1 && root != 1));
}
