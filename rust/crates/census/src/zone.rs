//! The local time zone, read from a zone file as Go's `time` reads it, so that
//! a time a log writes without a zone means the same moment in both programs.

use std::path::Path;

use crate::agy::Stamp;

/// The most of a zone file that is read.
const MOST: u64 = 1 << 20;
const DAY: i64 = 86_400;

/// The offsets from UTC a place has had. The default is UTC.
#[derive(Debug, Default, PartialEq, Eq)]
pub struct Zone {
    /// Offset in seconds east of UTC, and whether it is daylight time.
    types: Vec<(i64, bool)>,
    /// When the offset changes, and to which of `types`.
    changes: Vec<(i64, usize)>,
    /// The `TZ` string that rules after the last change.
    extend: String,
}

/// The offset at a moment, and the times it holds between.
struct Span {
    offset: i64,
    start: i64,
    end: i64,
}

impl Zone {
    /// The zone this process is in: `TZ` if it is set, else `/etc/localtime`.
    /// What cannot be read is UTC.
    pub fn local() -> Zone {
        let tz = std::env::var_os("TZ").map(|v| v.to_string_lossy().into_owned());
        Zone::named(tz.as_deref())
    }

    /// The zone a `TZ` value names; `None` is an unset `TZ`.
    fn named(tz: Option<&str>) -> Zone {
        let Some(tz) = tz else {
            return Zone::file(Path::new("/etc/localtime")).unwrap_or_default();
        };
        let tz = tz.strip_prefix(':').unwrap_or(tz);
        if tz.starts_with('/') {
            return Zone::file(Path::new(tz)).unwrap_or_default();
        }
        if tz.is_empty() || tz == "UTC" {
            return Zone::default();
        }
        [
            "/usr/share/zoneinfo",
            "/usr/share/lib/zoneinfo",
            "/usr/lib/locale/TZ",
            "/etc/zoneinfo",
        ]
        .iter()
        .find_map(|dir| Zone::file(&Path::new(dir).join(tz)))
        .unwrap_or_default()
    }

    fn file(path: &Path) -> Option<Zone> {
        // Looked at before it is opened: opening a pipe would wait.
        let meta = std::fs::metadata(path).ok()?;
        if !meta.is_file() || meta.len() > MOST {
            return None;
        }
        Zone::parse(&std::fs::read(path).ok()?)
    }

    /// A zone file (TZif, RFC 8536). Leap seconds are passed over, as Go does.
    pub fn parse(data: &[u8]) -> Option<Zone> {
        let mut rest = data;
        let head = take(&mut rest, 20)?;
        // No other version is read, as Go reads none.
        let twice = match (&head[..4], head[4]) {
            (b"TZif", 0) => false,
            (b"TZif", b'2' | b'3') => true,
            _ => return None,
        };
        let mut counts = header_counts(&mut rest)?;
        let mut size = 4;
        if twice {
            // The 32-bit data comes first and says nothing the rest does not.
            let [utc, std, leap, times, types, chars] = counts;
            take(&mut rest, times.checked_mul(5)?)?;
            take(&mut rest, types.checked_mul(6)?)?;
            take(&mut rest, chars)?;
            take(&mut rest, leap.checked_mul(8)?)?;
            take(&mut rest, std.checked_add(utc)?)?;
            // Go passes over the second header's name and version unread.
            take(&mut rest, 20)?;
            counts = header_counts(&mut rest)?;
            size = 8;
        }
        let [utc, std, leap, times, types, chars] = counts;
        let when = take(&mut rest, times.checked_mul(size)?)?;
        let which = take(&mut rest, times)?;
        let info = take(&mut rest, types.checked_mul(6)?)?;
        take(&mut rest, chars)?;
        take(&mut rest, leap.checked_mul(size + 4)?)?;
        take(&mut rest, std)?;
        take(&mut rest, utc)?;

        if types == 0 {
            return None;
        }
        let types: Vec<(i64, bool)> = info
            .as_chunks::<6>()
            .0
            .iter()
            .map(|t| (usize::from(t[5]) < chars).then(|| (signed(&t[..4]), t[4] != 0)))
            .collect::<Option<_>>()?;
        let mut changes: Vec<(i64, usize)> = when
            .chunks_exact(size)
            .zip(which)
            .map(|(at, &i)| (usize::from(i) < types.len()).then(|| (signed(at), usize::from(i))))
            .collect::<Option<_>>()?;
        if changes.is_empty() {
            changes.push((i64::MIN, 0));
        }
        let extend = match rest {
            // A byte stays one byte: a name's length is counted in them.
            [b'\n', inner @ .., b'\n'] => inner
                .iter()
                .map(|&b| if b.is_ascii() { char::from(b) } else { '?' })
                .collect(),
            _ => String::new(),
        };
        Some(Zone {
            types,
            changes,
            extend,
        })
    }

    /// The Unix time of a local time, as Go's `time.Date` gives it: a time
    /// that a change of clocks skips or repeats is settled the way Go does.
    pub fn unix(&self, s: Stamp) -> i64 {
        let month = i64::from(s.month) - 1;
        let year = s.year.clamp(-1_000_000_000, 1_000_000_000) + month.div_euclid(12);
        let days = days_from_civil(year, month.rem_euclid(12) + 1, 1) + i64::from(s.day) - 1;
        let clock = i64::from(s.hour) * 3600 + i64::from(s.minute) * 60 + i64::from(s.second);
        let local = days * DAY + clock;
        let mut span = self.at(local);
        if span.offset != 0 {
            let utc = local - span.offset;
            if utc < span.start || utc >= span.end {
                span = self.at(utc);
            }
        }
        local - span.offset
    }

    /// The local year of a moment.
    pub fn year(&self, unix: i64) -> i64 {
        // Far past any file's time, and short of overflowing the rule's sums.
        let unix = unix.clamp(-(1 << 55), 1 << 55);
        civil_year((unix + self.at(unix).offset).div_euclid(DAY))
    }

    fn at(&self, t: i64) -> Span {
        let Some(&(first, _)) = self.changes.first() else {
            return Span {
                offset: 0,
                start: i64::MIN,
                end: i64::MAX,
            };
        };
        if t < first {
            return Span {
                offset: self.types[self.before_first()].0,
                start: i64::MIN,
                end: first,
            };
        }
        let i = self.changes.partition_point(|&(at, _)| at <= t) - 1;
        let (start, kind) = self.changes[i];
        let next = self.changes.get(i + 1);
        if next.is_none() {
            if let Some(span) = rules(&self.extend, start, t) {
                return span;
            }
        }
        Span {
            offset: self.types[kind].0,
            start,
            end: next.map_or(i64::MAX, |&(at, _)| at),
        }
    }

    /// Which type holds before the first change.
    fn before_first(&self) -> usize {
        if !self.changes.iter().any(|&(_, kind)| kind == 0) {
            return 0;
        }
        let standard = |&(_, daylight): &(i64, bool)| !daylight;
        let first = self.changes[0].1;
        if self.types[first].1 {
            if let Some(i) = self.types[..first].iter().rposition(standard) {
                return i;
            }
        }
        self.types.iter().position(standard).unwrap_or(0)
    }
}

/// The six counts of a header: UTC flags, standard flags, leap seconds,
/// changes, types and name bytes.
fn header_counts(rest: &mut &[u8]) -> Option<[usize; 6]> {
    let mut counts = [0; 6];
    for (count, bytes) in counts.iter_mut().zip(take(rest, 24)?.as_chunks::<4>().0) {
        *count = usize::try_from(signed(bytes)).ok()?;
    }
    Some(counts)
}

fn take<'a>(rest: &mut &'a [u8], n: usize) -> Option<&'a [u8]> {
    let (head, tail) = rest.split_at_checked(n)?;
    *rest = tail;
    Some(head)
}

/// A big-endian two's-complement number of one to eight bytes.
fn signed(bytes: &[u8]) -> i64 {
    let first = i64::from(bytes[0] as i8);
    bytes[1..]
        .iter()
        .fold(first, |n, &b| (n << 8) | i64::from(b))
}

/// Howard Hinnant's `days_from_civil`: days from 1970-01-01.
fn days_from_civil(year: i64, month: i64, day: i64) -> i64 {
    let y = if month <= 2 { year - 1 } else { year };
    let era = y.div_euclid(400);
    let yoe = y - era * 400;
    let doy = (153 * ((month + 9) % 12) + 2) / 5 + day - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146_097 + doe - 719_468
}

/// The year a day from 1970-01-01 falls in.
fn civil_year(days: i64) -> i64 {
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z - era * 146_097;
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    // The reckoning's year starts in March.
    yoe + era * 400 + i64::from(doy >= 306)
}

fn leap(year: i64) -> bool {
    year % 4 == 0 && (year % 100 != 0 || year % 400 == 0)
}

/// The offset a `TZ` string gives at `t`, after the last change at `last`; none
/// if Go would not read the string.
fn rules(tz: &str, last: i64, t: i64) -> Option<Span> {
    let s = name(tz)?;
    let (std, s) = offset(s)?;
    // The string says what to add to local time; offsets here are the reverse.
    let std = -std;
    if s.is_empty() || s.starts_with(',') {
        return Some(Span {
            offset: std,
            start: last,
            end: i64::MAX,
        });
    }
    let s = name(s)?;
    let (dst, s) = if s.is_empty() || s.starts_with(',') {
        (std + 3600, s)
    } else {
        let (o, s) = offset(s)?;
        (-o, s)
    };
    let s = if s.is_empty() { ",M3.2.0,M11.1.0" } else { s };
    let s = s.strip_prefix([',', ';'])?;
    let (from, s) = rule(s)?;
    let (to, s) = rule(s.strip_prefix(',')?)?;
    if !s.is_empty() {
        return None;
    }

    // Go's sums, kept though they look wrong: `t % DAY` is negative before
    // 1970 while the day is rounded down, and the last span below ends after
    // 365 days in a leap year too. Cases `zone.before-1970.*` hold the first.
    let days = t.div_euclid(DAY);
    let year = civil_year(days);
    let into = (days - days_from_civil(year, 1, 1)) * DAY + t % DAY;
    let new_year = t - into;
    let mut first = from.seconds(year, std);
    let mut second = to.seconds(year, dst);
    let (mut outside, mut inside) = (std, dst);
    // South of the equator the year starts in daylight time.
    if second < first {
        (first, second) = (second, first);
        (outside, inside) = (inside, outside);
    }
    Some(if into < first {
        Span {
            offset: outside,
            start: new_year,
            end: first + new_year,
        }
    } else if into >= second {
        Span {
            offset: outside,
            start: second + new_year,
            end: new_year + 365 * DAY,
        }
    } else {
        Span {
            offset: inside,
            start: first + new_year,
            end: second + new_year,
        }
    })
}

/// Passes over a zone's name, plain or in angle brackets.
fn name(s: &str) -> Option<&str> {
    if let Some(quoted) = s.strip_prefix('<') {
        return quoted.split_once('>').map(|(_, rest)| rest);
    }
    let end = s
        .find(|c: char| c.is_ascii_digit() || matches!(c, ',' | '-' | '+'))
        .unwrap_or(s.len());
    (end >= 3).then(|| &s[end..])
}

/// A number from `least` to `most` at the start of `s`.
fn number(s: &str, least: i64, most: i64) -> Option<(i64, &str)> {
    let end = s.find(|c: char| !c.is_ascii_digit()).unwrap_or(s.len());
    let mut n = 0;
    for b in s[..end].bytes() {
        n = n * 10 + i64::from(b - b'0');
        if n > most {
            return None;
        }
    }
    (end > 0 && n >= least).then(|| (n, &s[end..]))
}

/// `[+-]h[:m[:s]]` in seconds.
fn offset(s: &str) -> Option<(i64, &str)> {
    let (sign, s) = match s.as_bytes().first()? {
        b'+' => (1, &s[1..]),
        b'-' => (-1, &s[1..]),
        _ => (1, s),
    };
    let (hours, mut s) = number(s, 0, 24 * 7)?;
    let mut total = hours * 3600;
    for unit in [60, 1] {
        let Some(after) = s.strip_prefix(':') else {
            break;
        };
        let (n, after) = number(after, 0, 59)?;
        total += n * unit;
        s = after;
    }
    Some((sign * total, s))
}

/// The day of the year a change falls on.
enum On {
    /// `Jn`: 1 to 365, never counting 29 February.
    Julian(i64),
    /// `n`: 0 to 365, counting it.
    Day(i64),
    /// `Mm.w.d`: the `w`th weekday `d` of month `m`, 5 meaning the last.
    Weekday { month: i64, week: i64, day: i64 },
}

struct Rule {
    on: On,
    /// Local seconds after midnight.
    time: i64,
}

impl Rule {
    /// Seconds from the start of `year` to the change, in UTC.
    fn seconds(&self, year: i64, offset: i64) -> i64 {
        let day = match self.on {
            On::Julian(n) => n - 1 + i64::from(leap(year) && n >= 60),
            On::Day(n) => n,
            On::Weekday { month, week, day } => {
                let start = days_from_civil(year, month, 1);
                let next = days_from_civil(year + month / 12, month % 12 + 1, 1);
                // 1970-01-01 was a Thursday.
                let mut d = (day - (start + 4).rem_euclid(7)).rem_euclid(7);
                for _ in 1..week {
                    if d + 7 >= next - start {
                        break;
                    }
                    d += 7;
                }
                d + start - days_from_civil(year, 1, 1)
            }
        };
        day * DAY + self.time - offset
    }
}

fn rule(s: &str) -> Option<(Rule, &str)> {
    let (on, s) = if let Some(s) = s.strip_prefix('J') {
        let (n, s) = number(s, 1, 365)?;
        (On::Julian(n), s)
    } else if let Some(s) = s.strip_prefix('M') {
        let (month, s) = number(s, 1, 12)?;
        let (week, s) = number(s.strip_prefix('.')?, 1, 5)?;
        let (day, s) = number(s.strip_prefix('.')?, 0, 6)?;
        (On::Weekday { month, week, day }, s)
    } else {
        let (n, s) = number(s, 0, 365)?;
        (On::Day(n), s)
    };
    let (time, s) = match s.strip_prefix('/') {
        Some(s) => offset(s)?,
        None => (2 * 3600, s),
    };
    Some((Rule { on, time }, s))
}

#[cfg(test)]
mod tests {
    use super::Zone;

    #[test]
    fn the_year_of_an_absurd_time_does_not_overflow() {
        let zone = Zone {
            types: vec![(3600, false)],
            changes: vec![(0, 0)],
            extend: "EST5EDT,M3.2.0,M11.1.0".into(),
        };
        assert!(zone.year(i64::MAX) > 0);
        assert!(zone.year(i64::MIN) < 0);
    }

    #[test]
    fn a_tz_that_names_nothing_is_utc() {
        for tz in [
            "",
            "UTC",
            ":UTC",
            "/no/such/zone",
            "No/Such_Zone",
            "/dev/null",
        ] {
            assert_eq!(Zone::named(Some(tz)), Zone::default(), "{tz}");
        }
    }
}
