//! One answer of the mail-counts command: the port of `parseCounts` in
//! `mailcounts.go`. The cases are `contracts/v1/collector/mail.json`.
//!
//! Stricter than Go: a time is RFC 3339 with an upper-case `T` and `Z`, with a
//! point or, as Go also allows, a comma before the fraction, where Go's parser
//! also takes such as a one-digit hour; and a name twice in one object is
//! refused.

use std::collections::BTreeMap;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use crate::json::{decode, fields, Read};

/// The mail waiting for one mailbox.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Mail {
    pub unread: i64,
    pub pending: i64,
    /// Unix seconds of the oldest pending mail, zero where none is.
    pub oldest: i64,
}

#[derive(Debug, PartialEq, Eq)]
pub struct Counts {
    /// When the service took the counts, its fraction kept: how old an answer
    /// is decides whether it says anything.
    pub at: SystemTime,
    pub mailboxes: BTreeMap<String, Mail>,
}

/// The counts by mailbox, or nothing: one thing wrong rejects the whole answer.
pub fn parse(answer: &[u8]) -> Option<Counts> {
    let answer = decode(answer).ok()?;
    let top = fields(&answer, &["at", "mailboxes"]).ok()?;
    let Some(Read::List(list)) = top[1] else {
        return None;
    };
    let at = instant(text(top[0])?)?;
    let mut mailboxes = BTreeMap::new();
    for mailbox in list {
        let f = fields(mailbox, &["name", "unread", "pending", "oldest_pending_at"]).ok()?;
        let name = text(f[0])?;
        let (unread, pending) = (count(f[1])?, count(f[2])?);
        let oldest = match f[3] {
            None | Some(Read::Null) => None,
            // Whole seconds, as they are compared.
            time => Some(unix(text(time)?)?.0),
        };
        // Pending mail has its time, and none has none.
        if name.is_empty() || oldest.is_some() != (pending > 0) {
            return None;
        }
        let mail = Mail {
            unread,
            pending,
            oldest: oldest.unwrap_or(0),
        };
        if mailboxes.insert(name.to_owned(), mail).is_some() {
            return None;
        }
    }
    Some(Counts { at, mailboxes })
}

fn text(value: Option<&Read>) -> Option<&str> {
    match value {
        Some(Read::Text(s)) => Some(s),
        _ => None,
    }
}

/// A count that is there, whole and not below zero.
fn count(value: Option<&Read>) -> Option<i64> {
    match value {
        Some(Read::Number(n)) => n.parse().ok().filter(|n| *n >= 0),
        _ => None,
    }
}

fn instant(time: &str) -> Option<SystemTime> {
    let (seconds, nanos) = unix(time)?;
    let whole = Duration::from_secs(seconds.unsigned_abs());
    let second = if seconds < 0 {
        UNIX_EPOCH.checked_sub(whole)?
    } else {
        UNIX_EPOCH.checked_add(whole)?
    };
    second.checked_add(Duration::from_nanos(nanos.into()))
}

/// The Unix second of an RFC 3339 time, and its nanoseconds past that second.
fn unix(time: &str) -> Option<(i64, u32)> {
    let b = time.as_bytes();
    let number = |from: usize, len: usize| -> Option<i64> {
        let digits = b.get(from..from + len)?;
        digits.iter().try_fold(0, |n, d| {
            d.is_ascii_digit().then(|| n * 10 + i64::from(d - b'0'))
        })
    };
    let at = |i: usize, c: u8| (b.get(i) == Some(&c)).then_some(());
    let (year, month, day) = (number(0, 4)?, number(5, 2)?, number(8, 2)?);
    let (hour, minute, second) = (number(11, 2)?, number(14, 2)?, number(17, 2)?);
    for (i, c) in [(4, b'-'), (7, b'-'), (10, b'T'), (13, b':'), (16, b':')] {
        at(i, c)?;
    }
    let leap = year % 4 == 0 && (year % 100 != 0 || year % 400 == 0);
    let days = match month {
        1 | 3 | 5 | 7 | 8 | 10 | 12 => 31,
        4 | 6 | 9 | 11 => 30,
        2 => 28 + i64::from(leap),
        _ => return None,
    };
    if day < 1 || day > days || hour > 23 || minute > 59 || second > 59 {
        return None;
    }
    let mut rest = 19;
    let mut nanos = 0;
    if matches!(b.get(rest), Some(b'.' | b',')) {
        let digits = b[rest + 1..]
            .iter()
            .take_while(|d| d.is_ascii_digit())
            .count();
        if digits == 0 {
            return None;
        }
        // Past the ninth digit there is nothing to keep.
        for place in 0..9 {
            let digit = if place < digits {
                b[rest + 1 + place] - b'0'
            } else {
                0
            };
            nanos = nanos * 10 + u32::from(digit);
        }
        rest += 1 + digits;
    }
    let offset = match b.get(rest)? {
        b'Z' if b.len() == rest + 1 => 0,
        sign @ (b'+' | b'-') if b.len() == rest + 6 => {
            let (h, m) = (number(rest + 1, 2)?, number(rest + 4, 2)?);
            at(rest + 3, b':')?;
            if h > 23 || m > 59 {
                return None;
            }
            (h * 3600 + m * 60) * if *sign == b'+' { 1 } else { -1 }
        }
        _ => return None,
    };
    // Days from 1970-01-01, counting years from March.
    let y = year - i64::from(month <= 2);
    let era = y.div_euclid(400);
    let of_era = y - era * 400;
    let of_year = (153 * ((month + 9) % 12) + 2) / 5 + day - 1;
    let day_of_era = of_era * 365 + of_era / 4 - of_era / 100 + of_year;
    let since_1970 = era * 146_097 + day_of_era - 719_468;
    let seconds = since_1970 * 86_400 + hour * 3600 + minute * 60 + second - offset;
    Some((seconds, nanos))
}
