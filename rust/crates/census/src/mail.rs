//! The mail-counts command: the port of `mailcounts.go`. [`parse`] reads one
//! answer (`contracts/v1/collector/mail.json`); [`Counter`] asks for them and
//! keeps the last one (`contracts/v1/collector/mail-counter.json`).
//!
//! Stricter than Go: a time is RFC 3339 with an upper-case `T` and `Z`, with a
//! point or, as Go also allows, a comma before the fraction, where Go's parser
//! also takes such as a one-digit hour; and a name twice in one object is
//! refused. A refusal is looked for in all the client said on standard error,
//! where Go keeps only the first and last 32 KiB of it.

use std::collections::BTreeMap;
use std::ffi::{OsStr, OsString};
use std::process::Command;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use crate::command::{output, Failure};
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

/// The service is asked no more often than this.
const EVERY: Duration = Duration::from_secs(60);
/// An answer older than this says nothing.
const KEPT: Duration = Duration::from_secs(180);
/// How long the client has to answer.
const PATIENCE: Duration = Duration::from_secs(3);
/// The client where the inventory names none.
const CLIENT: &str = "openagentinbox-client";

/// Why the last question gave no counts, in the words Go uses.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Trouble {
    NotAMailbox,
    Refused,
    NoAnswer,
    TooLarge,
    NotUnderstood,
    NotCurrent,
}

impl std::fmt::Display for Trouble {
    fn fmt(&self, f: &mut std::fmt::Formatter) -> std::fmt::Result {
        f.write_str(match self {
            Trouble::NotAMailbox => "mailSeat is not a mailbox name",
            Trouble::Refused => "the mail service refused this mailbox the counts",
            Trouble::NoAnswer => "the mail client could not give counts",
            Trouble::TooLarge => "the mail counts were too large",
            Trouble::NotUnderstood => "the mail counts were not understood",
            Trouble::NotCurrent => "the mail counts are not current",
        })
    }
}

/// What a look at the counter gives.
#[derive(Debug)]
pub struct Reading<'a> {
    /// The counts by mailbox, where an answer still says something.
    pub counts: Option<&'a BTreeMap<String, Mail>>,
    /// Whether this look asked.
    pub asked: bool,
    /// Why that question failed. A look that did not ask has none.
    pub trouble: Option<Trouble>,
}

/// The last answer for one mailbox: `mailCounter`.
#[derive(Debug, Default)]
pub struct Counter {
    seat: String,
    client: OsString,
    asked: Option<SystemTime>,
    /// When the counts kept were taken.
    answered: Option<SystemTime>,
    counts: Option<BTreeMap<String, Mail>>,
}

impl Counter {
    /// The latest counts as `seat`, the inventory's `mailSeat`, asking `client`
    /// again when they are due. With no seat nothing is asked.
    pub fn read(&mut self, seat: &str, client: &OsStr, at: SystemTime) -> Reading<'_> {
        if self.seat != seat || self.client != client {
            *self = Counter {
                seat: seat.to_owned(),
                client: client.to_owned(),
                ..Counter::default()
            };
        }
        // A time before `from` is no time since it.
        let since = |from: SystemTime| at.duration_since(from).unwrap_or_default();
        let asked = !seat.is_empty() && self.asked.is_none_or(|then| since(then) >= EVERY);
        let mut trouble = None;
        if asked {
            self.asked = Some(at);
            let current = ask(client, seat).and_then(|counts| {
                let ahead = counts.at.duration_since(at).unwrap_or_default();
                if since(counts.at) > KEPT || ahead > EVERY {
                    return Err(Trouble::NotCurrent);
                }
                Ok(counts)
            });
            match current {
                Ok(counts) => {
                    self.answered = Some(counts.at.min(at));
                    self.counts = Some(counts.mailboxes);
                }
                Err(why) => {
                    if why == Trouble::Refused {
                        self.counts = None;
                    }
                    trouble = Some(why);
                }
            }
        }
        let old = self.answered.is_none_or(|taken| since(taken) > KEPT);
        Reading {
            counts: self.counts.as_ref().filter(|_| !old),
            asked,
            trouble,
        }
    }
}

/// Asks the client, which holds the credential, for one answer.
fn ask(client: &OsStr, seat: &str) -> Result<Counts, Trouble> {
    if !crate::valid_id(seat.as_bytes()) {
        return Err(Trouble::NotAMailbox);
    }
    let client = if client.is_empty() {
        OsStr::new(CLIENT)
    } else {
        client
    };
    let mut command = Command::new(client);
    command.args(["--seat", seat, "mail-counts"]);
    let out = output(&mut command, Instant::now() + PATIENCE).map_err(|e| match e {
        // What the client said is only searched for a refusal: it is not ours
        // to log.
        Failure::Exited(_, said, _) if refusal(&said) => Trouble::Refused,
        _ => Trouble::NoAnswer,
    })?;
    if out.len() > 1 << 20 {
        return Err(Trouble::TooLarge);
    }
    parse(&out).ok_or(Trouble::NotUnderstood)
}

/// Whether `401` or `403` stands in `said` as a word of its own.
fn refusal(said: &[u8]) -> bool {
    said.split(|b| !(b.is_ascii_alphanumeric() || *b == b'_'))
        .any(|word| word == b"401" || word == b"403")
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
