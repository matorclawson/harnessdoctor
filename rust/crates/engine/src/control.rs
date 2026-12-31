//! Treat control notifications as invalidations only. Never retain terminal bytes.
use super::*;
use std::{
    collections::BTreeSet,
    process::{Child, Command, Stdio},
};
pub type Dirty = BTreeSet<String>;
#[derive(Default)]
struct Signals {
    expected: usize,
    header: Vec<u8>,
    frames: Vec<Vec<u8>>,
    bytes: usize,
    attached: bool,
    ready: bool,
    closed: bool,
    all: bool,
    dirty: Dirty,
}
impl Signals {
    fn line(&mut self, line: &[u8]) {
        if self.closed {
            return;
        }
        if !self.header.is_empty() {
            if line.strip_prefix(b"%end ") == Some(self.header.as_slice()) {
                self.header.clear();
                self.expected -= 1;
                return;
            }
            if line.strip_prefix(b"%error ") == Some(self.header.as_slice()) {
                self.closed = true;
                return;
            }
            self.bytes += line.len() + 1;
            if self.bytes > 8 << 20 {
                self.closed = true;
                return;
            }
            let frame = self.frames.last_mut().unwrap();
            frame.extend_from_slice(line);
            frame.push(10);
            return;
        }
        if let Some(header) = line.strip_prefix(b"%begin ") {
            if self.attached && self.expected > 0 {
                if header.split(|&b| b == 32).count() != 3
                    || !header.iter().all(|b| b.is_ascii_digit() || *b == 32)
                {
                    self.closed = true;
                    return;
                }
                self.header = header.to_vec();
                self.frames.push(vec![]);
            }
            return;
        }
        if line.starts_with(b"%end ") {
            self.attached = true;
        }
        self.notify(line)
    }
    fn notify(&mut self, line: &[u8]) {
        let Some(tag) = line.split(|c| *c == b' ').next() else {
            return;
        };
        match tag {
            b"%output" | b"%extended-output" => {
                let Some(p) = line.split(|c| *c == b' ').nth(1) else {
                    return;
                };
                if p.len() > 1
                    && p.len() <= 12
                    && p[0] == b'%'
                    && p[1..].iter().all(u8::is_ascii_digit)
                    && self.dirty.len() < 4096
                {
                    self.dirty.insert(String::from_utf8_lossy(p).into_owned());
                } else {
                    self.all = true
                }
            }
            b"%session-changed" | b"%end" => {
                self.ready = true;
                self.all = true
            }
            b"%exit" | b"%error" => self.closed = true,
            b"%begin" | b"%client-session-changed" => (),
            // No collected field holds a window name, and tmux renames windows
            // by itself as their commands change.
            b"%window-renamed" | b"%unlinked-window-renamed" => (),
            _ => self.all = true,
        }
    }
}
// Only numeric fields needed for invalidation cross the idle control pipe.
// window_activity is available on 3.5a and may have only second resolution.
const METADATA: &str =
    "list-panes -a -F '#{pane_id} #{pane_dead} #{pane_pid} #{window_id} #{window_activity} #{history_size} #{pane_in_mode} #{cursor_x} #{cursor_y} #{alternate_on}'\n";
const POLL: Duration = Duration::from_millis(250);
#[derive(Clone, Copy, PartialEq, Eq)]
struct Stamp {
    identity: (u8, u64, u64),
    activity: u64,
    screen: [u64; 5],
}
type Stamps = std::collections::HashMap<u64, (Stamp, Option<i64>)>;

fn changes(data: &[u8], previous: &mut Stamps, wall: i64, dirty: &mut Dirty) -> Option<bool> {
    let mut next = Stamps::with_capacity(previous.len());
    let mut full = false;
    let mut moved = std::collections::HashSet::new();
    let mut ambiguous = Vec::new();
    for row in std::str::from_utf8(data).ok()?.lines() {
        let mut fields = row.split(' ');
        let id = fields.next()?.strip_prefix('%')?.parse::<u64>().ok()?;
        let dead = fields.next()?.parse::<u8>().ok()?;
        let pid = fields.next()?.parse::<u64>().ok()?;
        let window = fields.next()?.strip_prefix('@')?.parse::<u64>().ok()?;
        let activity = match fields.next()? {
            "" => 0,
            t => t.parse::<u64>().ok()?,
        };
        let mut screen = [0; 5];
        for item in &mut screen {
            *item = fields.next()?.parse().ok()?;
        }
        if fields.next().is_some() || dead > 1 || screen[4] > 1 {
            return None;
        }
        let stamp = Stamp {
            identity: (dead, pid, window),
            activity,
            screen,
        };
        // A capture after the clock bucket closes covers any writes in that bucket.
        // Use observation time to bound the retry even on a skewed server clock.
        let mut pending = (activity > 0 && activity >= wall as u64).then_some(wall);
        if let Some(&(old, due)) = previous.get(&id) {
            full |= old.identity != stamp.identity;
            let trailing = due.is_some_and(|t| wall > t);
            if old.screen != screen {
                moved.insert(window);
            }
            if !trailing
                && pending.is_some()
                && old.identity == stamp.identity
                && old.screen == screen
                && old.activity != activity
            {
                // Never discard a possible simultaneous in-place redraw.
                ambiguous.push((id, window));
            } else if old != stamp || trailing {
                dirty.insert(format!("%{id}"));
            }
            if activity == old.activity {
                pending = due.filter(|_| !trailing);
            }
        } else {
            full = true
        }
        if next
            .insert(id, (stamp, pending))
            .is_some_and(|(first, _)| first != stamp)
        {
            return None;
        }
    }
    if next.is_empty() {
        return None;
    }
    for (id, window) in ambiguous {
        if !moved.contains(&window) {
            dirty.insert(format!("%{id}"));
        }
    }
    full |= previous.len() != next.len();
    *previous = next;
    Some(full)
}
// Write only the remaining suffix after partial progress. Polling and replies
// share one absolute deadline. The stream cannot be reused after a timeout.
fn send_until<W: Write + std::os::fd::AsFd>(
    writer: &mut W,
    mut bytes: &[u8],
    deadline: Instant,
) -> io::Result<()> {
    use rustix::event::{poll, PollFd, PollFlags, Timespec};
    let flags = rustix::fs::fcntl_getfl(&*writer)?;
    if !flags.contains(rustix::fs::OFlags::NONBLOCK) {
        rustix::fs::fcntl_setfl(&*writer, flags | rustix::fs::OFlags::NONBLOCK)?;
    }
    while !bytes.is_empty() {
        if Instant::now() >= deadline {
            return Err(io::ErrorKind::TimedOut.into());
        }
        match writer.write(bytes) {
            Ok(0) => return Err(io::ErrorKind::WriteZero.into()),
            Ok(n) => bytes = &bytes[n..],
            Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
            Err(e) if e.kind() == io::ErrorKind::WouldBlock => {
                let left = deadline.saturating_duration_since(Instant::now());
                let timeout = Timespec {
                    tv_sec: left.as_secs() as _,
                    tv_nsec: left.subsec_nanos() as _,
                };
                let mut fds = [PollFd::new(&*writer, PollFlags::OUT)];
                match poll(&mut fds, Some(&timeout)) {
                    Err(rustix::io::Errno::INTR) => continue,
                    Err(e) => return Err(e.into()),
                    Ok(0) => return Err(io::ErrorKind::TimedOut.into()),
                    Ok(_) if !fds[0].revents().contains(PollFlags::OUT) => {
                        return Err(io::ErrorKind::BrokenPipe.into())
                    }
                    _ => (),
                }
            }
            Err(e) => return Err(e),
        }
    }
    Ok(())
}

fn budget(count: usize) -> Duration {
    Duration::from_millis(500 + 15 * count.min(234) as u64).min(Duration::from_secs(4))
}

// Full placement records contain paths and grouped-session membership absent
// from the numeric heartbeat. Keep only in memory for this connection.
#[derive(Default)]
struct Placement(std::collections::HashMap<String, Vec<Vec<u8>>>);
impl Placement {
    fn refresh(&mut self, frame: &[u8]) {
        self.0.clear();
        for line in frame.split(|&b| b == 10).filter(|l| !l.is_empty()) {
            let Some(id) = line
                .split(|&b| b == 9)
                .next()
                .and_then(|id| std::str::from_utf8(id).ok())
            else {
                continue;
            };
            self.0.entry(id.into()).or_default().push(line.to_vec());
        }
    }
    fn subset(&self, dirty: &Dirty, stamps: &Stamps) -> Option<Vec<u8>> {
        let mut data = Vec::new();
        for id in dirty {
            let (stamp, _) = stamps.get(&id.strip_prefix('%')?.parse::<u64>().ok()?)?;
            for line in self.0.get(id)? {
                let mut columns = line.splitn(5, |&b| b == 9);
                let _ = columns.next()?;
                let dead = columns.next()?;
                let pid = columns.next()?;
                let _ = columns.next()?;
                let tail = columns.next()?;
                if dead != stamp.identity.0.to_string().as_bytes()
                    || pid != stamp.identity.1.to_string().as_bytes()
                    || tail.iter().filter(|&&b| b == 9).count() < 3
                {
                    return None;
                }
                let prefix = format!(
                    "{id}\t{}\t{}\t{}\t",
                    stamp.identity.0, stamp.identity.1, stamp.activity
                );
                data.extend_from_slice(prefix.as_bytes());
                data.extend_from_slice(tail);
                data.push(10);
            }
        }
        Some(data)
    }
}
pub struct Control {
    stamps: Stamps,
    placement: Placement,
    checked: i64,
    poll: Instant,
    signal: Arc<(Mutex<Signals>, Condvar)>,
    child: Option<Child>,
    retry: Instant,
    named: bool,
    auto: bool,
    full: Instant,
}
impl Drop for Control {
    fn drop(&mut self) {
        self.stop()
    }
}
impl Control {
    pub fn new() -> Self {
        Self {
            stamps: Stamps::new(),
            placement: Placement::default(),
            checked: 0,
            poll: Instant::now(),
            signal: Default::default(),
            child: None,
            retry: Instant::now(),
            named: false,
            auto: false,
            full: Instant::now(),
        }
    }
    fn stop(&mut self) {
        if let Some(mut p) = self.child.take() {
            let _ = p.kill();
            let _ = p.wait();
        }
        if self.named {
            self.auto = true;
            self.named = false;
            self.retry = Instant::now();
        }
        self.signal = Default::default();
        self.stamps.clear();
        self.placement.0.clear();
        self.poll = Instant::now();
    }
    fn connect(&mut self, cfg: &Value) -> io::Result<()> {
        let name = cfg["controlSession"]
            .as_str()
            .filter(|n| {
                !n.is_empty()
                    && n.len() <= 128
                    && n.bytes()
                        .all(|b| b.is_ascii_alphanumeric() || b"_-".contains(&b))
            })
            .filter(|_| !self.auto);
        self.named = name.is_some();
        let mut cmd = Command::new("tmux");
        if let Some(sock) = cfg["socket"].as_str() {
            cmd.args(["-S", sock]);
        }
        // -N: never start a server. A collector stopped mid-attach would otherwise
        // leave that server and this client behind.
        cmd.args([
            "-C",
            "-N",
            "attach-session",
            "-r",
            "-E",
            "-f",
            "ignore-size",
        ]);
        if let Some(n) = name {
            cmd.args(["-t", &format!("={n}")]);
        }
        let mut child = cmd
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn()?;
        let mut out = child.stdout.take().unwrap();
        self.child = Some(child);
        self.poll = Instant::now() + POLL;
        let signals = self.signal.clone();
        thread::spawn(move || {
            let mut buf = [0; 8192];
            let mut prefix = Vec::with_capacity(64);
            while let Ok(n) = out.read(&mut buf) {
                if n == 0 {
                    break;
                }
                let mut state = signals.0.lock().unwrap();
                for &b in &buf[..n] {
                    if b == b'\n' {
                        state.line(&prefix);
                        prefix.clear()
                    } else if !state.header.is_empty() && prefix.len() >= (1 << 20) {
                        state.closed = true;
                        break;
                    } else if prefix.len() < 64 || !state.header.is_empty() {
                        prefix.push(b)
                    }
                }
                signals.1.notify_one();
            }
            signals.0.lock().unwrap().closed = true;
            signals.1.notify_one();
        });
        Ok(())
    }
    pub fn request(
        &mut self,
        ids: &[String],
        deadline: Instant,
        dirty: Option<&Dirty>,
    ) -> Option<Vec<Vec<u8>>> {
        let mut cmd = String::new();
        if ids.is_empty() {
            if let Some(subset) = dirty.and_then(|d| self.placement.subset(d, &self.stamps)) {
                return Some(vec![subset]);
            }
            self.placement.0.clear();
            cmd = format!(
                "list-panes -a -F '{}'\n",
                harnessdoctor_census::sweep::FORMAT
            )
        } else {
            for id in ids {
                let digits = id.strip_prefix('%')?;
                if digits.is_empty()
                    || digits.len() > 10
                    || !digits.bytes().all(|b| b.is_ascii_digit())
                {
                    return None;
                }
                cmd.push_str(&format!("capture-pane -p -t {id}\n"));
            }
        }
        let frames = self.rpc(&cmd, ids.len().max(1), deadline)?;
        if ids.is_empty() {
            self.placement.refresh(frames.first()?);
        }
        Some(frames)
    }
    fn rpc(&mut self, cmd: &str, count: usize, deadline: Instant) -> Option<Vec<Vec<u8>>> {
        let writer = self.child.as_mut()?.stdin.as_mut()?;
        let deadline = deadline.min(Instant::now() + budget(count));
        {
            let mut state = self.signal.0.lock().unwrap();
            if !state.attached || state.closed {
                return None;
            }
            state.expected = count;
            state.bytes = 0;
        }
        let sent = send_until(writer, cmd.as_bytes(), deadline);
        if sent.is_ok() {
            let (mut state, _) = self
                .signal
                .1
                .wait_timeout_while(
                    self.signal.0.lock().unwrap(),
                    deadline.saturating_duration_since(Instant::now()),
                    |s| s.expected > 0 && !s.closed,
                )
                .unwrap();
            if state.expected == 0 && !state.closed {
                return Some(std::mem::take(&mut state.frames));
            }
            eprintln!(
                "Control RPC {} pending={} total={count}",
                if state.closed {
                    "closed"
                } else {
                    "reply deadline"
                },
                state.expected
            );
        } else if let Err(e) = sent {
            eprintln!("Control RPC write {:?} total={count}", e.kind());
        }
        self.retry = Instant::now() + Duration::from_secs(15);
        self.stop();
        None
    }
    // An empty set is an idle tick. None requests a complete reconciliation.
    pub fn wait(&mut self, cfg: &Value, interval: Duration) -> Option<Dirty> {
        if self.child.is_none() && Instant::now() >= self.retry {
            self.retry = Instant::now() + Duration::from_secs(15);
            if let Err(e) = self.connect(cfg) {
                eprintln!("Control unavailable, polling: {e}");
            }
        }
        if self.child.is_none() {
            thread::sleep(interval);
            return None;
        }
        let s = &self.signal;
        let state = s.0.lock().unwrap();
        // Spawn and initial attach may exceed a short dashboard refresh interval.
        // Do not issue an RPC until the attach command's closing frame arrives.
        let timeout = if state.attached {
            interval.min(self.poll.saturating_duration_since(Instant::now()))
        } else {
            Duration::from_secs(2)
        };
        let (mut g, _) =
            s.1.wait_timeout_while(state, timeout, |g| {
                !g.closed && (!g.attached || (!g.all && g.dirty.is_empty()))
            })
            .unwrap();
        if !g.attached || !g.ready || g.closed {
            let was_live = g.ready;
            drop(g);
            self.stop();
            if was_live {
                self.retry = Instant::now();
            }
            eprintln!("Control disconnected, polling");
            return None;
        }
        if !g.dirty.is_empty() && !g.all && Instant::now() < self.poll {
            drop(g);
            thread::sleep(
                Duration::from_millis(20).min(self.poll.saturating_duration_since(Instant::now())),
            );
            g = s.0.lock().unwrap();
        }
        let mut dirty = std::mem::take(&mut g.dirty);
        let mut all = std::mem::take(&mut g.all);
        drop(g);
        // Prioritize output once, but never starve other sessions under continuous output.
        let late = Instant::now().saturating_duration_since(self.poll);
        if all
            || (Instant::now() >= self.poll
                && (dirty.is_empty() || late >= Duration::from_millis(20)))
        {
            let at = Instant::now();
            self.poll = at + POLL;
            let wall = now();
            let Some(frames) = self.rpc(METADATA, 1, at + Duration::from_millis(600)) else {
                return None;
            };
            let result = frames
                .first()
                .and_then(|data| changes(data, &mut self.stamps, wall, &mut dirty));
            // Unknown formats force a full sweep, never a false idle tick.
            all |= result.unwrap_or(true) || wall < self.checked;
            self.checked = wall;
        }
        if all || self.full.elapsed() >= Duration::from_secs(30) {
            self.full = Instant::now();
            None
        } else {
            Some(dirty)
        }
    }
}
#[test]
fn coalesces() {
    let mut s = Signals::default();
    for _ in 0..100 {
        s.notify(b"%output %19 sensitive body")
    }
    s.notify(b"%extended-output %20 0 : hidden");
    assert_eq!(s.dirty, Dirty::from(["%19".into(), "%20".into()]));
    s.notify(b"%window-renamed @1 cat");
    s.notify(b"%unlinked-window-renamed @2 cat");
    assert!(!s.all);
    s.notify(b"%layout-change @1");
    assert!(s.all);
    s.notify(b"%exit");
    assert!(s.closed);
}

#[test]
fn framed_replies_preserve_notifications() {
    let mut state = Signals {
        attached: true,
        ready: true,
        expected: 2,
        ..Default::default()
    };
    for line in [
        "%begin 10 2 1",
        "%end 9 1 1",
        "Working",
        "%end 10 2 1",
        "%output %5 text",
        "%begin 10 3 1",
        "",
        "%end 10 3 1",
    ] {
        state.line(line.as_bytes())
    }
    assert_eq!(state.expected, 0);
    assert_eq!(state.frames[0], b"%end 9 1 1\nWorking\n");
    assert_eq!(state.frames[1], b"\n");
    assert!(state.dirty.contains("%5") && !state.closed);
    state.expected = 1;
    state.line(b"%begin 10 4 1");
    state.line(b"%error 10 4 1");
    assert!(state.closed);
}

#[test]
fn server_wide_dirty_and_coarse_clock() {
    let mut stamps = Stamps::new();
    let mut dirty = Dirty::new();
    let mut check = |t: u64, x: u64, wall: i64| {
        let data = format!("%1 0 101 @1 {t} 0 0 {x} 0 0\n%2 0 102 @2  0 0 0 0 0\n");
        dirty.clear();
        let full = changes(data.as_bytes(), &mut stamps, wall, &mut dirty);
        (full, dirty.clone())
    };
    assert_eq!(check(0, 0, 8).0, Some(true));
    assert_eq!(check(0, 0, 9), (Some(false), Dirty::new()));
    let one = Dirty::from(["%1".into()]);
    assert_eq!(check(0, 1, 9).1, one);
    assert_eq!(check(9, 1, 9).1, one);
    assert!(check(9, 1, 9).1.is_empty());
    assert_eq!(check(9, 1, 10).1, one);
    assert!(check(9, 1, 11).1.is_empty());
    assert_eq!(changes(b"%1 0 101 @1 ", &mut stamps, 11, &mut dirty), None);
    assert_eq!(stamps.len(), 2);
    assert_eq!(
        changes(b"%1 1 101 @1 11 0 0 0 0 0", &mut stamps, 11, &mut dirty),
        Some(true)
    );
}

#[test]
fn backpressure_preserves_suffix_and_bounds_stalls() {
    use std::io::pipe;
    let (mut reader, mut writer) = pipe().unwrap();
    let payload: Vec<u8> = (0..2_000_000).map(|x| (x % 251) as u8).collect();
    let expected = payload.clone();
    let worker = thread::spawn(move || {
        thread::sleep(Duration::from_millis(30));
        let mut read = Vec::new();
        reader.read_to_end(&mut read).unwrap();
        assert!(read == expected);
    });
    send_until(
        &mut writer,
        &payload,
        Instant::now() + Duration::from_secs(5),
    )
    .unwrap();
    drop(writer);
    worker.join().unwrap();
    let (_reader, mut stalled) = pipe().unwrap();
    assert_eq!(
        send_until(
            &mut stalled,
            &payload,
            Instant::now() + Duration::from_millis(40)
        )
        .unwrap_err()
        .kind(),
        io::ErrorKind::TimedOut
    );
    assert_eq!(budget(74), Duration::from_millis(1610));
    assert_eq!(budget(1040), Duration::from_secs(4));
}
#[test]
fn sibling_movement_defers_but_does_not_lose_in_place_updates() {
    let mut stamps = Stamps::new();
    let mut dirty = Dirty::new();
    let rows = |t, x| format!("%1 0 101 @9 {t} 0 0 {x} 0 0\n%2 0 102 @9 {t} 0 0 0 0 0\n");
    changes(rows(2, 1).as_bytes(), &mut stamps, 4, &mut dirty).unwrap();
    changes(rows(5, 2).as_bytes(), &mut stamps, 5, &mut dirty).unwrap();
    assert_eq!(dirty, Dirty::from(["%1".into()]));
    dirty.clear();
    changes(rows(6, 3).as_bytes(), &mut stamps, 6, &mut dirty).unwrap();
    assert!(dirty.contains("%2"));
    let mut placement = Placement::default();
    placement.refresh(b"%1\t0\t101\t2\t2\t1.2\ts\t/src\n%1\t0\t101\t2\t2\t1.2\tu\t/src\n");
    let ids = Dirty::from(["%1".into()]);
    let frame = placement.subset(&ids, &stamps).unwrap();
    assert_eq!(frame.iter().filter(|&&b| b == 10).count(), 2);
    assert!(frame.starts_with(b"%1\t0\t101\t6\t"));
    placement.refresh(b"%1\t0\t999\t2\t2\t1.2\ts\t/src\n");
    assert!(placement.subset(&ids, &stamps).is_none());
}
