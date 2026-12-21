//! Minimal JSON decoder for compact transcript lines. No outside crates.
//! Returns `None` on any parse error; never panics.

use std::collections::BTreeMap;

#[derive(Clone, Debug, PartialEq)]
pub(crate) enum Val {
    Null,
    Bool(bool),
    Int(i64),
    /// A number that is not an integer that fits: only its being a number counts.
    Num,
    Str(String),
    Arr(Vec<Val>),
    Obj(BTreeMap<String, Val>),
}

impl Val {
    /// The string value, or `""` for Null.
    pub(crate) fn str(&self) -> &str {
        match self {
            Val::Str(s) => s,
            Val::Null => "",
            _ => "",
        }
    }

    /// The boolean value, or `false` for Null.
    pub(crate) fn bool(&self) -> bool {
        matches!(self, Val::Bool(true))
    }

    /// Look up a key in an object as Go's decoder does: the exact name, else one
    /// differing in case. `Val::Null` for missing or non-object.
    pub(crate) fn get(&self, key: &str) -> &Val {
        if let Val::Obj(m) = self {
            if let Some(x) = m.get(key) {
                return x;
            }
            if let Some((_, x)) = m.iter().find(|(k, _)| k.eq_ignore_ascii_case(key)) {
                return x;
            }
        }
        &Val::Null
    }

    pub(crate) fn is_null(&self) -> bool {
        matches!(self, Val::Null)
    }
}

struct P<'a> {
    s: &'a [u8],
    pos: usize,
}

impl<'a> P<'a> {
    fn new(s: &'a [u8]) -> Self {
        P { s, pos: 0 }
    }

    fn ws(&mut self) {
        while self.pos < self.s.len() && matches!(self.s[self.pos], b' ' | b'\t' | b'\n' | b'\r') {
            self.pos += 1;
        }
    }

    fn peek(&mut self) -> Option<u8> {
        self.ws();
        self.s.get(self.pos).copied()
    }

    fn eat(&mut self) -> Option<u8> {
        self.ws();
        let b = self.s.get(self.pos).copied()?;
        self.pos += 1;
        Some(b)
    }

    fn expect(&mut self, b: u8) -> Option<()> {
        (self.eat()? == b).then_some(())
    }

    fn val(&mut self) -> Option<Val> {
        match self.peek()? {
            b'"' => {
                self.pos += 1;
                Some(Val::Str(self.string()?))
            }
            b'{' => {
                self.pos += 1;
                self.object()
            }
            b'[' => {
                self.pos += 1;
                self.array()
            }
            b't' => {
                self.pos += 1;
                (self.s.get(self.pos..self.pos + 3) == Some(b"rue")).then(|| {
                    self.pos += 3;
                    Val::Bool(true)
                })
            }
            b'f' => {
                self.pos += 1;
                (self.s.get(self.pos..self.pos + 4) == Some(b"alse")).then(|| {
                    self.pos += 4;
                    Val::Bool(false)
                })
            }
            b'n' => {
                self.pos += 1;
                (self.s.get(self.pos..self.pos + 3) == Some(b"ull")).then(|| {
                    self.pos += 3;
                    Val::Null
                })
            }
            b'-' | b'0'..=b'9' => self.number(),
            _ => None,
        }
    }

    fn string(&mut self) -> Option<String> {
        let mut units: Vec<u16> = Vec::new();
        loop {
            let b = *self.s.get(self.pos)?;
            self.pos += 1;
            match b {
                b'"' => break,
                b'\\' => {
                    let esc = *self.s.get(self.pos)?;
                    self.pos += 1;
                    match esc {
                        b'u' => {
                            let hex = self.s.get(self.pos..self.pos + 4)?;
                            self.pos += 4;
                            let n = u16::from_str_radix(std::str::from_utf8(hex).ok()?, 16).ok()?;
                            units.push(n);
                            continue;
                        }
                        b'b' => units.extend_from_slice('\x08'.encode_utf16(&mut [0; 2])),
                        b'f' => units.extend_from_slice('\x0c'.encode_utf16(&mut [0; 2])),
                        b'n' => units.extend_from_slice('\n'.encode_utf16(&mut [0; 2])),
                        b'r' => units.extend_from_slice('\r'.encode_utf16(&mut [0; 2])),
                        b't' => units.extend_from_slice('\t'.encode_utf16(&mut [0; 2])),
                        b'"' | b'\\' | b'/' => {
                            units.extend_from_slice((esc as char).encode_utf16(&mut [0; 2]))
                        }
                        _ => return None,
                    }
                }
                c if c < 0x20 => return None,
                _ => {
                    // Multi-byte UTF-8: collect the full codepoint.
                    let start = self.pos - 1;
                    let extra = match b {
                        0x00..=0x7f => 0,
                        0xc0..=0xdf => 1,
                        0xe0..=0xef => 2,
                        0xf0..=0xf7 => 3,
                        _ => return None,
                    };
                    if extra > 0 {
                        self.pos += extra;
                    }
                    let slice = self.s.get(start..self.pos)?;
                    let ch = std::str::from_utf8(slice).ok()?.chars().next()?;
                    ch.encode_utf16(&mut [0u16; 2])
                        .iter()
                        .for_each(|&u| units.push(u));
                }
            }
        }
        Some(String::from_utf16_lossy(&units))
    }

    fn number(&mut self) -> Option<Val> {
        let start = self.pos;
        let digits = |p: &mut Self| {
            let from = p.pos;
            while p.pos < p.s.len() && p.s[p.pos].is_ascii_digit() {
                p.pos += 1;
            }
            p.pos - from
        };
        if self.s.get(self.pos) == Some(&b'-') {
            self.pos += 1;
        }
        match self.s.get(self.pos)? {
            b'0' => self.pos += 1,
            b'1'..=b'9' => {
                digits(self);
            }
            _ => return None,
        }
        let mut whole = true;
        if self.s.get(self.pos) == Some(&b'.') {
            self.pos += 1;
            whole = false;
            if digits(self) == 0 {
                return None;
            }
        }
        if matches!(self.s.get(self.pos), Some(b'e' | b'E')) {
            self.pos += 1;
            whole = false;
            if matches!(self.s.get(self.pos), Some(b'+' | b'-')) {
                self.pos += 1;
            }
            if digits(self) == 0 {
                return None;
            }
        }
        let text = std::str::from_utf8(self.s.get(start..self.pos)?).ok()?;
        match text.parse::<i64>() {
            Ok(n) if whole => Some(Val::Int(n)),
            _ => Some(Val::Num),
        }
    }

    fn object(&mut self) -> Option<Val> {
        let mut m = BTreeMap::new();
        self.ws();
        if self.s.get(self.pos) == Some(&b'}') {
            self.pos += 1;
            return Some(Val::Obj(m));
        }
        loop {
            self.expect(b'"')?;
            let key = self.string()?;
            self.expect(b':')?;
            let v = self.val()?;
            m.insert(key, v);
            self.ws();
            match self.s.get(self.pos).copied()? {
                b',' => {
                    self.pos += 1;
                }
                b'}' => {
                    self.pos += 1;
                    break;
                }
                _ => return None,
            }
        }
        Some(Val::Obj(m))
    }

    fn array(&mut self) -> Option<Val> {
        let mut a = Vec::new();
        self.ws();
        if self.s.get(self.pos) == Some(&b']') {
            self.pos += 1;
            return Some(Val::Arr(a));
        }
        loop {
            a.push(self.val()?);
            self.ws();
            match self.s.get(self.pos).copied()? {
                b',' => {
                    self.pos += 1;
                }
                b']' => {
                    self.pos += 1;
                    break;
                }
                _ => return None,
            }
        }
        Some(Val::Arr(a))
    }
}

/// Parse a compact JSON value from a UTF-8 byte slice. Returns `None` on error.
///
/// Bytes that are not UTF-8 become U+FFFD, as Go's decoder does: inside a
/// string they are text, anywhere else a syntax error.
pub(crate) fn parse(s: &[u8]) -> Option<Val> {
    parse_in(s, false)
}

/// The first JSON value of the bytes, whatever follows it, as `json.Decoder`
/// takes one.
pub(crate) fn parse_first(s: &[u8]) -> Option<Val> {
    parse_in(s, true)
}

fn parse_in(s: &[u8], first: bool) -> Option<Val> {
    let s = String::from_utf8_lossy(s);
    let mut p = P::new(s.as_bytes());
    let v = p.val()?;
    p.ws();
    (first || p.pos == p.s.len()).then_some(v)
}

/// Parse an RFC 3339 timestamp, "YYYY-MM-DDTHH:MM:SS[.frac](Z|+hh:mm|-hh:mm)",
/// to Unix seconds, as Go's `time.RFC3339Nano` does: an offset is applied, a
/// date that does not exist is refused, and so is a leap second.
#[cfg(test)]
pub(crate) fn rfc3339_unix(s: &str) -> Option<i64> {
    rfc3339(s).map(|(secs, _)| secs)
}

/// An RFC 3339 timestamp as Unix seconds and the nanoseconds after them.
pub(crate) fn rfc3339(s: &str) -> Option<(i64, u32)> {
    let b = s.as_bytes();
    if b.len() < 20 || !s.is_ascii() {
        return None;
    }
    if b[4] != b'-' || b[7] != b'-' || b[10] != b'T' || b[13] != b':' || b[16] != b':' {
        return None;
    }
    let num = |i: usize, n: usize| -> Option<i64> {
        let d = b.get(i..i + n)?;
        if !d.iter().all(u8::is_ascii_digit) {
            return None;
        }
        Some(d.iter().fold(0i64, |a, c| a * 10 + (c - b'0') as i64))
    };
    let (year, month, day) = (num(0, 4)?, num(5, 2)?, num(8, 2)?);
    let (hour, min, sec) = (num(11, 2)?, num(14, 2)?, num(17, 2)?);
    let mut i = 19;
    let mut nanos = 0u32;
    if b[i] == b'.' || b[i] == b',' {
        i += 1;
        let start = i;
        while i < b.len() && b[i].is_ascii_digit() {
            if i - start < 9 {
                nanos = nanos * 10 + (b[i] - b'0') as u32;
            }
            i += 1;
        }
        if i == start {
            return None;
        }
        for _ in (i - start).min(9)..9 {
            nanos *= 10;
        }
    }
    let offset = match b.get(i)? {
        b'Z' if i + 1 == b.len() => 0,
        sign @ (b'+' | b'-') if i + 6 == b.len() && b[i + 3] == b':' => {
            let (h, m) = (num(i + 1, 2)?, num(i + 4, 2)?);
            if h > 24 || m > 60 {
                return None;
            }
            let o = h * 3600 + m * 60;
            if *sign == b'-' {
                -o
            } else {
                o
            }
        }
        _ => return None,
    };
    if !(1..=12).contains(&month) || hour > 23 || min > 59 || sec > 59 {
        return None;
    }
    let leap = (year % 4 == 0 && year % 100 != 0) || year % 400 == 0;
    let dim = match month {
        1 | 3 | 5 | 7 | 8 | 10 | 12 => 31,
        4 | 6 | 9 | 11 => 30,
        _ if leap => 29,
        _ => 28,
    };
    if day < 1 || day > dim {
        return None;
    }
    let secs = days_from_civil(year, month, day) * 86400 + hour * 3600 + min * 60 + sec - offset;
    Some((secs, nanos))
}

/// Days from 1970-01-01 to a valid civil date (proleptic Gregorian).
fn days_from_civil(y: i64, m: i64, d: i64) -> i64 {
    let y = if m <= 2 { y - 1 } else { y };
    let era = y.div_euclid(400);
    let yoe = y - era * 400;
    let doy = (153 * (if m > 2 { m - 3 } else { m + 9 }) + 2) / 5 + d - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146097 + doe - 719468
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rfc3339_epoch() {
        assert_eq!(rfc3339_unix("1970-01-01T00:00:00Z"), Some(0));
        assert_eq!(rfc3339_unix("2026-01-01T00:00:00Z"), Some(1_767_225_600));
        assert_eq!(rfc3339_unix("2026-01-01T00:00:01Z"), Some(1_767_225_601));
        assert_eq!(rfc3339_unix("2026-01-01T00:00:03Z"), Some(1_767_225_603));
        assert_eq!(
            rfc3339_unix("2026-01-01T00:00:02.123Z"),
            Some(1_767_225_602)
        );
        assert_eq!(
            rfc3339_unix("2026-01-01T01:00:00+01:00"),
            Some(1_767_225_600)
        );
        assert_eq!(
            rfc3339_unix("2025-12-31T19:00:00-05:00"),
            Some(1_767_225_600)
        );
        assert_eq!(rfc3339_unix("2026-02-31T00:00:00Z"), None);
        assert_eq!(rfc3339_unix("2024-02-29T00:00:00Z"), Some(1_709_164_800));
        assert_eq!(rfc3339_unix("2026-01-01T00:00:60Z"), None);
        assert_eq!(rfc3339_unix("2026-01-01T00:00:00"), None);
        assert_eq!(rfc3339_unix("1969-12-31T23:59:59Z"), Some(-1));
        assert_eq!(
            rfc3339("2026-01-01T00:00:02.5Z"),
            Some((1_767_225_602, 500_000_000))
        );
        assert_eq!(
            rfc3339("2026-01-01T00:00:02.123456789123Z"),
            Some((1_767_225_602, 123_456_789))
        );
    }

    #[test]
    fn parse_object() {
        let v = parse(br#"{"type":"assistant","isSidechain":false,"n":3}"#).unwrap();
        assert_eq!(v.get("type").str(), "assistant");
        assert!(!v.get("isSidechain").bool());
        assert!(v.get("missing").is_null());
    }

    #[test]
    fn parse_nested() {
        let v = parse(br#"{"message":{"model":"claude-opus-5-5"}}"#).unwrap();
        assert_eq!(v.get("message").get("model").str(), "claude-opus-5-5");
    }
}
