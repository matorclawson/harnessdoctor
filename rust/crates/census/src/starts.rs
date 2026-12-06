//! When processes began, as `ps -o pid=,lstart=` lists them. This is the port of
//! `parseStarts` in `logs.go`; `contracts/v1/collector/process-starts.json`
//! holds the cases both must pass.

use std::collections::BTreeMap;

use crate::civil::{days_from_civil, days_in, nanoseconds};
use crate::go::{atoi, fields};

/// A process's start as seconds since the epoch and nanoseconds.
pub type Start = (i64, i64);

/// The start of each process a listing has a line for, the last line of a
/// process counting. A line with other than six words, a process number that is
/// no number, or a time that is not `Mon Jan 2 15:04:05 2006` is passed over.
pub fn parse_starts(listing: &[u8]) -> BTreeMap<i64, Start> {
    let mut out = BTreeMap::new();
    for line in listing.split(|&b| b == b'\n') {
        let f = fields(line);
        if f.len() != 6 {
            continue;
        }
        let (pid, ok) = atoi(&f[0]);
        if let (true, Some(began)) = (ok, began(&f[1..])) {
            out.insert(pid, began);
        }
    }
    out
}

const WEEKDAYS: [&[u8]; 7] = [b"Sun", b"Mon", b"Tue", b"Wed", b"Thu", b"Fri", b"Sat"];
const MONTHS: [&[u8]; 12] = [
    b"Jan", b"Feb", b"Mar", b"Apr", b"May", b"Jun", b"Jul", b"Aug", b"Sep", b"Oct", b"Nov", b"Dec",
];

/// Go's `match`: the same letters in any case, anything else the same byte.
fn same(a: &[u8], b: &[u8]) -> bool {
    a.len() == b.len()
        && a.iter()
            .zip(b)
            .all(|(&x, &y)| x == y || (x | 0x20 == y | 0x20 && (x | 0x20).is_ascii_lowercase()))
}

/// `time.Parse("Mon Jan 2 15:04:05 2006", …)` of five words joined by spaces,
/// as UTC. Go reads the weekday and does not check it against the date, takes a
/// day and an hour of one or two digits, and, though the layout has none, a
/// fraction of a second after the seconds.
fn began(w: &[Vec<u8>]) -> Option<Start> {
    WEEKDAYS.iter().find(|d| same(&w[0], d))?;
    let month = MONTHS.iter().position(|m| same(&w[1], m))? as i64 + 1;
    let day = match w[2][..] {
        [a] if a.is_ascii_digit() => i64::from(a - b'0'),
        [a, b] if a.is_ascii_digit() && b.is_ascii_digit() => {
            i64::from(a - b'0') * 10 + i64::from(b - b'0')
        }
        _ => return None,
    };
    let year = match w[4][..] {
        [a, b, c, d] if [a, b, c, d].iter().all(u8::is_ascii_digit) => [a, b, c, d]
            .iter()
            .fold(0i64, |n, &c| n * 10 + i64::from(c - b'0')),
        _ => return None,
    };
    if day < 1 || day > days_in(month, year) {
        return None;
    }
    let t = &w[3];
    let two = |at: usize| -> Option<i64> {
        match t.get(at..at + 2)? {
            [a, b] if a.is_ascii_digit() && b.is_ascii_digit() => {
                Some(i64::from(a - b'0') * 10 + i64::from(b - b'0'))
            }
            _ => None,
        }
    };
    let (hour, at) = match two(0) {
        Some(h) => (h, 2),
        None if t.first()?.is_ascii_digit() => (i64::from(t[0] - b'0'), 1),
        None => return None,
    };
    if hour > 23 || t.get(at) != Some(&b':') || t.get(at + 3) != Some(&b':') {
        return None;
    }
    let (minute, second) = (two(at + 1)?, two(at + 4)?);
    if minute > 59 || second > 59 {
        return None;
    }
    let rest = &t[at + 6..];
    let nsec = match rest {
        [] => 0,
        [b'.' | b',', digits @ ..]
            if !digits.is_empty() && digits.iter().all(u8::is_ascii_digit) =>
        {
            nanoseconds(digits)
        }
        _ => return None,
    };
    Some((
        days_from_civil(year, month, day) * 86400 + hour * 3600 + minute * 60 + second,
        nsec,
    ))
}
