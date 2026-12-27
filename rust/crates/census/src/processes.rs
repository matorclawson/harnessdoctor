//! What `ps` says of when processes began and `lsof` of what they hold open:
//! `parseStarts` and the reading half of `openFiles` in `logs.go`. The commands
//! are not run here.
//!
//! One difference: a fraction of a second, which `ps` does not print, is refused
//! where Go reads it.

use std::collections::BTreeMap;

use crate::go::{atoi, fields};

const MONTHS: [&[u8]; 12] = [
    b"jan", b"feb", b"mar", b"apr", b"may", b"jun", b"jul", b"aug", b"sep", b"oct", b"nov", b"dec",
];
const DAYS: [&[u8]; 7] = [b"sun", b"mon", b"tue", b"wed", b"thu", b"fri", b"sat"];

/// A number of at least `least` digits and at most `most`, and nothing else.
fn digits(s: &[u8], least: usize, most: usize) -> Option<i64> {
    let plain = (least..=most).contains(&s.len()) && s.iter().all(u8::is_ascii_digit);
    plain.then(|| s.iter().fold(0, |n, &b| n * 10 + i64::from(b - b'0')))
}

/// Days from 1970-01-01.
fn days(year: i64, month: i64, day: i64) -> i64 {
    let (y, m) = if month > 2 {
        (year, month - 3)
    } else {
        (year - 1, month + 9)
    };
    y * 365 + y.div_euclid(4) - y.div_euclid(100) + y.div_euclid(400) + (153 * m + 2) / 5 + day
        - 719_469
}

/// `Mon Jan 2 15:04:05 2006` in UTC, in its five fields, as Unix seconds.
fn moment(parts: &[Vec<u8>]) -> Option<i64> {
    let [weekday, month, day, clock, year] = parts else {
        return None;
    };
    let among = |names: &[&[u8]], s: &[u8]| names.iter().position(|n| n.eq_ignore_ascii_case(s));
    among(&DAYS, weekday)?;
    let month = i64::try_from(among(&MONTHS, month)?).ok()? + 1;
    let mut clock = clock.split(|&b| b == b':');
    let hour = digits(clock.next()?, 1, 2).filter(|&h| h < 24)?;
    let minute = digits(clock.next()?, 2, 2).filter(|&m| m < 60)?;
    let second = digits(clock.next()?, 2, 2).filter(|&s| s < 60)?;
    let (day, year) = (digits(day, 1, 2)?, digits(year, 4, 4)?);
    let leap = year % 4 == 0 && (year % 100 != 0 || year % 400 == 0);
    let long = match month {
        2 => 28 + i64::from(leap),
        4 | 6 | 9 | 11 => 30,
        _ => 31,
    };
    (clock.next().is_none() && (1..=long).contains(&day))
        .then(|| days(year, month, day) * 86_400 + hour * 3600 + minute * 60 + second)
}

/// When each process in the listing began, in Unix seconds.
pub fn starts(listing: &[u8]) -> BTreeMap<i64, i64> {
    let mut out = BTreeMap::new();
    for line in listing.split(|&b| b == b'\n') {
        let parts = fields(line);
        let Some((pid, rest)) = parts.split_first() else {
            continue;
        };
        if let ((pid, true), Some(began)) = (atoi(pid), moment(rest)) {
            out.insert(pid, began);
        }
    }
    out
}

/// The paths each process in the listing holds open, in the order listed.
pub fn open_files(listing: &[u8]) -> BTreeMap<i64, Vec<Vec<u8>>> {
    let mut out: BTreeMap<i64, Vec<Vec<u8>>> = BTreeMap::new();
    let mut pid = 0;
    for line in listing.split(|&b| b == b'\n') {
        if let Some(number) = line.strip_prefix(b"p") {
            pid = atoi(number).0;
        } else if line.starts_with(b"n/") {
            out.entry(pid).or_default().push(line[1..].to_vec());
        }
    }
    out
}
