//! Following a transcript: each sweep reads from where the last stopped, at
//! whole lines, and a long transcript seen for the first time from near its
//! end. Port of `tail` and `tailOf` in `collect.go`.

use std::fs::File;
use std::io::{self, Read, Seek, SeekFrom};
use std::os::unix::fs::{FileExt, MetadataExt};
use std::path::Path;

use crate::facts::version_name;
use crate::parse;
use crate::usage::{parse_usage, sound, Usage, NO_TURN};

/// Bytes of a transcript read in one sweep.
pub const WINDOW: i64 = 4 << 20;
/// Bytes read from the start of a Codex rollout.
const HEAD: usize = 256 << 10;
const BUFFER: usize = 65536;
/// A longer line is passed over unread.
const LONGEST: i64 = 1 << 20;

/// The harness version in the first record of a Codex rollout, which a reading
/// that begins near the end does not reach.
fn started_version(f: &File) -> String {
    let mut b = vec![0; HEAD];
    let mut n = 0;
    while n < HEAD {
        match f.read_at(&mut b[n..], n as u64) {
            Ok(0) | Err(_) => break,
            Ok(m) => n += m,
        }
    }
    let Some(end) = b[..n].iter().position(|&c| c == b'\n') else {
        return String::new();
    };
    match parse::parse(&b[..end]) {
        Some(v) if sound(&v) && v.view().text("type") == "session_meta" => {
            version_name(v.view().obj("payload").text("cli_version")).to_string()
        }
        _ => String::new(),
    }
}

/// Go's `bufio.Reader.ReadSlice('\n')` over a 64 KiB buffer: a line longer
/// than the buffer comes in pieces.
struct Slices<R> {
    r: R,
    buf: Vec<u8>,
    from: usize,
    to: usize,
    done: Option<io::ErrorKind>,
}

enum End {
    Line,
    Full,
    Eof,
}

impl<R: Read> Slices<R> {
    fn new(r: R) -> Self {
        Slices {
            r,
            buf: vec![0; BUFFER],
            from: 0,
            to: 0,
            done: None,
        }
    }

    fn read_slice(&mut self) -> io::Result<(Vec<u8>, End)> {
        loop {
            if let Some(i) = self.buf[self.from..self.to]
                .iter()
                .position(|&c| c == b'\n')
            {
                let p = self.buf[self.from..self.from + i + 1].to_vec();
                self.from += i + 1;
                return Ok((p, End::Line));
            }
            if self.done.is_some() {
                let p = self.buf[self.from..self.to].to_vec();
                self.from = self.to;
                return Ok((p, End::Eof));
            }
            if self.to - self.from >= BUFFER {
                let p = self.buf[self.from..self.to].to_vec();
                self.from = self.to;
                return Ok((p, End::Full));
            }
            if self.from > 0 {
                self.buf.copy_within(self.from..self.to, 0);
                self.to -= self.from;
                self.from = 0;
            }
            match self.r.read(&mut self.buf[self.to..]) {
                Ok(0) => self.done = Some(io::ErrorKind::UnexpectedEof),
                Ok(n) => self.to += n,
                Err(e) if e.kind() == io::ErrorKind::Interrupted => {}
                Err(e) => return Err(e),
            }
        }
    }
}

/// Reads what a transcript holds past where `u` stopped. Only the latest numbers
/// matter, so a long transcript seen for the first time is read from near its
/// end, from the first whole line there. Offsets are committed only at whole
/// lines, and an oversized line is drained without keeping its contents.
pub fn tail(path: &Path, cli: &str, u: Usage, window: &mut i64) -> (Usage, io::Result<()>) {
    match File::open(path) {
        Ok(f) => tail_of(f, cli, u, window),
        Err(e) => (u, Err(e)),
    }
}

pub fn tail_of(mut f: File, cli: &str, mut u: Usage, window: &mut i64) -> (Usage, io::Result<()>) {
    let st = match f.metadata() {
        Ok(st) => st,
        Err(e) => return (u, Err(e)),
    };
    let (ino, size) = (st.ino(), st.len() as i64);
    if u.file != ino || u.offset > size {
        u = Usage {
            file: ino,
            ..Usage::default()
        };
        if size <= WINDOW {
            u.turn_start = NO_TURN;
        }
    }
    if u.offset == 0 && size > WINDOW {
        u.offset = size - WINDOW;
        u.model_open = true;
        u.may_have_turned();
    }
    if cli == "Codex" && u.version.is_empty() && u.offset > 0 {
        u.version = started_version(&f);
    }
    // An offset inside a line, from there or from a line longer than a sweep
    // reads, means the rest of that line is passed over.
    let mut skip = false;
    if u.offset > 0 {
        let mut before = [0u8; 1];
        if let Err(e) = f.read_exact_at(&mut before, (u.offset - 1) as u64) {
            return (u, Err(e));
        }
        skip = before[0] != b'\n';
    }
    if size == u.offset {
        return (u, Ok(()));
    }
    if let Err(e) = f.seek(SeekFrom::Start(u.offset as u64)) {
        return (u, Err(e));
    }
    let mut r = Slices::new(f);
    let start = u.offset;
    while u.offset - start < WINDOW {
        let mut line = Vec::new();
        let mut length = 0i64;
        loop {
            let (p, end) = match r.read_slice() {
                Ok(x) => x,
                Err(e) => return (u, Err(e)),
            };
            length += p.len() as i64;
            if length <= LONGEST {
                line.extend_from_slice(&p);
            }
            match end {
                End::Full => {
                    if length >= WINDOW {
                        u.may_have_turned();
                        u.offset += length;
                        return (u, Ok(()));
                    }
                }
                End::Eof => return (u, Ok(())),
                End::Line => break,
            }
        }
        if length <= LONGEST && !skip {
            parse_usage(&line, cli, &mut u, window);
        } else {
            u.may_have_turned(); // a line passed over unread
        }
        skip = false;
        u.offset += length;
    }
    (u, Ok(()))
}
