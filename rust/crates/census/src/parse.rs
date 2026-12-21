//! Minimal JSON decoder for compact transcript lines. No outside crates.
//! Returns `None` on any parse error; never panics.

use std::collections::BTreeMap;

#[derive(Clone, Debug, PartialEq)]
pub(crate) enum Val {
    Null,
    Bool(bool),
    Int(i64),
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

    /// Look up a key in an object; `Val::Null` for missing or non-object.
    pub(crate) fn get(&self, key: &str) -> &Val {
        match self {
            Val::Obj(m) => m.get(key).unwrap_or(&Val::Null),
            _ => &Val::Null,
        }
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
        while self.pos < self.s.len() && self.s[self.pos].is_ascii_whitespace() {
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
        String::from_utf16(&units).ok()
    }

    fn number(&mut self) -> Option<Val> {
        let start = self.pos;
        if self.s.get(self.pos) == Some(&b'-') {
            self.pos += 1;
        }
        while self.pos < self.s.len() && self.s[self.pos].is_ascii_digit() {
            self.pos += 1;
        }
        let n: i64 = std::str::from_utf8(self.s.get(start..self.pos)?)
            .ok()?
            .parse()
            .ok()?;
        Some(Val::Int(n))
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
pub(crate) fn parse(s: &[u8]) -> Option<Val> {
    std::str::from_utf8(s).ok().and_then(|s| {
        let mut p = P::new(s.as_bytes());
        let v = p.val()?;
        p.ws();
        (p.pos == p.s.len()).then_some(v)
    })
}

/// Parse "YYYY-MM-DDTHH:MM:SS[.frac]Z" to Unix seconds (UTC only).
pub(crate) fn rfc3339_unix(s: &str) -> Option<i64> {
    let s = s.strip_suffix('Z')?;
    // Strip fractional seconds
    let s = if let Some((left, _)) = s.split_once('.') {
        left
    } else {
        s
    };
    if s.len() != 19 {
        return None;
    }
    let b = s.as_bytes();
    if b[4] != b'-' || b[7] != b'-' || b[10] != b'T' || b[13] != b':' || b[16] != b':' {
        return None;
    }
    let d2 = |i: usize| -> Option<i64> {
        let (a, b2) = (b[i], b[i + 1]);
        if !a.is_ascii_digit() || !b2.is_ascii_digit() {
            return None;
        }
        Some((a - b'0') as i64 * 10 + (b2 - b'0') as i64)
    };
    let d4 = |i: usize| -> Option<i64> {
        if !b[i..i + 4].iter().all(u8::is_ascii_digit) {
            return None;
        }
        Some(
            (b[i] - b'0') as i64 * 1000
                + (b[i + 1] - b'0') as i64 * 100
                + (b[i + 2] - b'0') as i64 * 10
                + (b[i + 3] - b'0') as i64,
        )
    };
    let year = d4(0)? as i32;
    let month = d2(5)? as i32;
    let day = d2(8)? as i32;
    let hour = d2(11)?;
    let min = d2(14)?;
    let sec = d2(17)?;
    if !(1..=12).contains(&month) || !(1..=31).contains(&day) || hour > 23 || min > 59 || sec > 60 {
        return None;
    }
    let days = days_since_epoch(year, month, day)?;
    Some(days * 86400 + hour * 3600 + min * 60 + sec)
}

fn days_since_epoch(year: i32, month: i32, day: i32) -> Option<i64> {
    if year < 1970 {
        return None;
    }
    let is_leap = |y: i32| (y % 4 == 0 && y % 100 != 0) || y % 400 == 0;
    let days_in_month = |y: i32, m: i32| -> i64 {
        match m {
            1 | 3 | 5 | 7 | 8 | 10 | 12 => 31,
            4 | 6 | 9 | 11 => 30,
            2 => {
                if is_leap(y) {
                    29
                } else {
                    28
                }
            }
            _ => 0,
        }
    };
    let mut days: i64 = 0;
    for y in 1970..year {
        days += if is_leap(y) { 366 } else { 365 };
    }
    for m in 1..month {
        days += days_in_month(year, m);
    }
    days += (day - 1) as i64;
    Some(days)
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
