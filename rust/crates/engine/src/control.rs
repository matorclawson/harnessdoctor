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
            _ => self.all = true,
        }
    }
}
pub struct Control {
    signal: Arc<(Mutex<Signals>, Condvar)>,
    child: Option<Child>,
    retry: Instant,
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
            signal: Default::default(),
            child: None,
            retry: Instant::now(),
            full: Instant::now(),
        }
    }
    fn stop(&mut self) {
        if let Some(mut p) = self.child.take() {
            let _ = p.kill();
            let _ = p.wait();
        }
        self.signal = Default::default();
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
            .ok_or_else(|| io::Error::other("invalid control session"))?;
        let mut cmd = Command::new("tmux");
        if let Some(sock) = cfg["socket"].as_str() {
            cmd.args(["-S", sock]);
        }
        let mut child = cmd
            .args([
                "-C",
                "attach-session",
                "-r",
                "-f",
                "ignore-size",
                "-t",
                &format!("={name}"),
            ])
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null())
            .spawn()?;
        let mut out = child.stdout.take().unwrap();
        self.child = Some(child);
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
    pub fn request(&mut self, ids: &[String], deadline: Instant) -> Option<Vec<Vec<u8>>> {
        let writer = self.child.as_mut()?.stdin.as_mut()?;
        let mut cmd = String::new();
        if ids.is_empty() {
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
        let deadline = deadline.min(Instant::now() + Duration::from_millis(600));
        {
            let mut state = self.signal.0.lock().unwrap();
            if !state.attached || state.closed {
                return None;
            }
            state.expected = ids.len().max(1);
            state.bytes = 0;
        }
        // A wedged control client must not stall telemetry.
        let flags = rustix::fs::fcntl_getfl(&*writer).ok()?;
        rustix::fs::fcntl_setfl(&*writer, flags | rustix::fs::OFlags::NONBLOCK).ok()?;
        if writer.write_all(cmd.as_bytes()).is_ok() {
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
        }
        self.stop();
        self.retry = Instant::now() + Duration::from_secs(30);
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
        let (mut g, _) =
            s.1.wait_timeout_while(
                s.0.lock().unwrap(),
                interval.min(Duration::from_secs(1)),
                |g| !g.closed && !g.all && g.dirty.is_empty(),
            )
            .unwrap();
        if !g.ready || g.closed {
            drop(g);
            self.stop();
            eprintln!("Control disconnected, polling");
            return None;
        }
        if !g.dirty.is_empty() && !g.all {
            drop(g);
            thread::sleep(Duration::from_millis(75));
            g = s.0.lock().unwrap();
        }
        let dirty = std::mem::take(&mut g.dirty);
        if std::mem::take(&mut g.all) || self.full.elapsed() >= Duration::from_secs(30) {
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
