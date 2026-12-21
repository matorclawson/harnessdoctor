//! Minimal JSON decoder for compact transcript lines. No outside crates.
//! Returns `None` on any parse error; never panics.

#[derive(Clone, Debug, PartialEq)]
pub(crate) enum Val {
    Null,
    Bool(bool),
    Int(i64),
    /// A number that is not an integer that fits: only its being a number counts.
    Num,
    Str(String),
    Arr(Vec<Val>),
    /// Every member, in input order: a name may come twice.
    Obj(Vec<(String, Val)>),
}

/// What kind of value a field of a struct takes.
#[derive(Clone, Copy)]
pub(crate) enum Kind {
    Text,
    Flag,
    Whole,
    Object,
}

fn folded(c: char) -> char {
    // Go folds names by simple Unicode folding: beside case, U+017F and U+212A.
    match c {
        '\u{17f}' => 's',
        '\u{212a}' => 'k',
        c => c.to_ascii_lowercase(),
    }
}

fn same_name(key: &str, name: &str) -> bool {
    key == name || key.chars().map(folded).eq(name.chars().map(folded))
}

impl Drop for Val {
    /// Takes a deep value apart without recursion.
    fn drop(&mut self) {
        let mut stack: Vec<Val> = Vec::new();
        let take = |v: &mut Val, stack: &mut Vec<Val>| match v {
            Val::Arr(a) => stack.extend(std::mem::take(a)),
            Val::Obj(m) => stack.extend(std::mem::take(m).into_iter().map(|(_, v)| v)),
            _ => {}
        };
        take(self, &mut stack);
        while let Some(mut v) = stack.pop() {
            take(&mut v, &mut stack);
        }
    }
}

impl Val {
    /// This value as the fields of a struct, as Go's decoder fills one: from an
    /// object, nothing from null, and no struct from anything else.
    pub(crate) fn view(&self) -> View<'_> {
        View(match self {
            Val::Obj(_) => vec![self],
            _ => Vec::new(),
        })
    }
}

/// The members of one or more objects that Go's decoder applies, in order, to
/// the same struct: a name given twice sets the field twice, the later value
/// winning, and an object given twice is merged into the struct, not replacing
/// it. Names match in any case.
#[derive(Clone)]
pub(crate) struct View<'a>(Vec<&'a Val>);

impl<'a> View<'a> {
    fn entries<'n>(&self, name: &'n str) -> impl Iterator<Item = &'a Val> + use<'a, 'n, '_> {
        self.0
            .iter()
            .flat_map(move |o| match o {
                Val::Obj(m) => m.as_slice(),
                _ => &[],
            })
            .filter(move |(k, _)| same_name(k, name))
            .map(|(_, v)| v)
    }

    /// Whether every value given for the field is of the type, or null. Go
    /// reports any other as an error, whatever comes after it.
    pub(crate) fn fits(&self, name: &str, kind: Kind) -> bool {
        self.entries(name).all(|v| {
            matches!(
                (kind, v),
                (_, Val::Null)
                    | (Kind::Text, Val::Str(_))
                    | (Kind::Flag, Val::Bool(_))
                    | (Kind::Whole, Val::Int(_))
                    | (Kind::Object, Val::Obj(_))
            )
        })
    }

    /// A string field: the last string given; a null or a value of another
    /// type leaves what was there.
    pub(crate) fn text(&self, name: &str) -> &'a str {
        self.entries(name)
            .filter_map(|v| {
                if let Val::Str(s) = v {
                    Some(s.as_str())
                } else {
                    None
                }
            })
            .last()
            .unwrap_or("")
    }

    pub(crate) fn flag(&self, name: &str) -> bool {
        self.entries(name)
            .filter_map(|v| if let Val::Bool(b) = v { Some(*b) } else { None })
            .last()
            .unwrap_or(false)
    }

    pub(crate) fn int(&self, name: &str) -> i64 {
        self.entries(name)
            .filter_map(|v| if let Val::Int(n) = v { Some(*n) } else { None })
            .last()
            .unwrap_or(0)
    }

    /// A struct field: every object given for it, merged in order.
    pub(crate) fn obj(&self, name: &str) -> View<'a> {
        View(
            self.entries(name)
                .filter(|v| matches!(v, Val::Obj(_)))
                .collect(),
        )
    }

    /// A field that points to a struct: null clears it, and an object after that
    /// starts it afresh. `None` while it is nil.
    pub(crate) fn ptr(&self, name: &str) -> Option<View<'a>> {
        let mut parts = Vec::new();
        for v in self.entries(name) {
            match v {
                Val::Null => parts.clear(),
                Val::Obj(_) => parts.push(v),
                _ => {}
            }
        }
        (!parts.is_empty()).then_some(View(parts))
    }

    /// A field kept as it came: the last value given, null included.
    pub(crate) fn raw(&self, name: &str) -> &'a Val {
        static NULL: Val = Val::Null;
        self.entries(name).last().unwrap_or(&NULL)
    }
}

struct P<'a> {
    s: &'a [u8],
    pos: usize,
}

/// How many objects and arrays may be open: Go refuses more.
const MAX_DEPTH: usize = 10000;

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

    /// A value, read with a stack of what is open, not by recursion: a line may
    /// nest as deep as Go allows (10000) and must not exhaust this thread's stack.
    fn val(&mut self) -> Option<Val> {
        enum Open {
            Arr(Vec<Val>),
            Obj(Vec<(String, Val)>, String),
        }
        let mut open: Vec<Open> = Vec::new();
        loop {
            let mut done = match self.peek()? {
                b'[' | b'{' => {
                    if open.len() >= MAX_DEPTH {
                        return None;
                    }
                    let curly = self.s[self.pos] == b'{';
                    self.pos += 1;
                    let close = if curly { b'}' } else { b']' };
                    if self.peek()? == close {
                        self.pos += 1;
                        if curly {
                            Val::Obj(Vec::new())
                        } else {
                            Val::Arr(Vec::new())
                        }
                    } else if curly {
                        self.expect(b'"')?;
                        let key = self.string()?;
                        self.expect(b':')?;
                        open.push(Open::Obj(Vec::new(), key));
                        continue;
                    } else {
                        open.push(Open::Arr(Vec::new()));
                        continue;
                    }
                }
                _ => self.scalar()?,
            };
            // The value is whole: put it where it belongs, closing what it ends.
            loop {
                match open.last_mut() {
                    None => return Some(done),
                    Some(Open::Arr(a)) => {
                        a.push(done);
                        match self.peek()? {
                            b',' => {
                                self.pos += 1;
                                break;
                            }
                            b']' => {
                                self.pos += 1;
                                let Some(Open::Arr(a)) = open.pop() else {
                                    return None;
                                };
                                done = Val::Arr(a);
                            }
                            _ => return None,
                        }
                    }
                    Some(Open::Obj(m, key)) => {
                        m.push((std::mem::take(key), done));
                        match self.peek()? {
                            b',' => {
                                self.pos += 1;
                                self.expect(b'"')?;
                                *key = self.string()?;
                                self.expect(b':')?;
                                break;
                            }
                            b'}' => {
                                self.pos += 1;
                                let Some(Open::Obj(m, _)) = open.pop() else {
                                    return None;
                                };
                                done = Val::Obj(m);
                            }
                            _ => return None,
                        }
                    }
                }
            }
        }
    }

    fn scalar(&mut self) -> Option<Val> {
        match self.peek()? {
            b'"' => {
                self.pos += 1;
                Some(Val::Str(self.string()?))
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
                            // Four hex digits, and nothing else: not a sign.
                            let hex = self.s.get(self.pos..self.pos + 4)?;
                            if !hex.iter().all(u8::is_ascii_hexdigit) {
                                return None;
                            }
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

/// An RFC 3339 timestamp as Unix seconds and the nanoseconds after them, read
/// as Go's `time.Parse(time.RFC3339Nano, …)` does: an hour may be one digit and a
/// fraction may follow a comma; the year, month, day, minute, second and zone
/// numbers are exactly as long as the layout says, and a year takes no sign.
pub(crate) fn rfc3339(s: &str) -> Option<(i64, u32)> {
    let b = s.as_bytes();
    let mut i = 0;
    let year = fixed(b, &mut i, 4)?;
    let expect = |c: u8, at: usize| (b.get(at) == Some(&c)).then_some(at + 1);
    i = expect(b'-', i)?;
    let month = fixed(b, &mut i, 2)?;
    i = expect(b'-', i)?;
    let day = fixed(b, &mut i, 2)?;
    i = expect(b'T', i)?;
    // The hour alone may be one digit.
    let hour = match (b.get(i)?, b.get(i + 1)) {
        (h, Some(n)) if h.is_ascii_digit() && n.is_ascii_digit() => fixed(b, &mut i, 2)?,
        (h, _) if h.is_ascii_digit() => {
            i += 1;
            (h - b'0') as i64
        }
        _ => return None,
    };
    i = expect(b':', i)?;
    let min = fixed(b, &mut i, 2)?;
    i = expect(b':', i)?;
    let sec = fixed(b, &mut i, 2)?;
    let mut nanos = 0u32;
    if matches!(b.get(i), Some(b'.' | b',')) && b.get(i + 1).is_some_and(u8::is_ascii_digit) {
        i += 1;
        let start = i;
        while i < b.len() && b[i].is_ascii_digit() {
            if i - start < 9 {
                nanos = nanos * 10 + (b[i] - b'0') as u32;
            }
            i += 1;
        }
        for _ in (i - start).min(9)..9 {
            nanos *= 10;
        }
    }
    let offset = match b.get(i)? {
        b'Z' if i + 1 == b.len() => 0,
        sign @ (b'+' | b'-') if i + 6 == b.len() && b[i + 3] == b':' => {
            i += 1;
            let h = fixed(b, &mut i, 2)?;
            i += 1;
            let m = fixed(b, &mut i, 2)?;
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

/// `n` digits exactly, from `at`.
fn fixed(b: &[u8], at: &mut usize, n: usize) -> Option<i64> {
    let d = b.get(*at..*at + n)?;
    if !d.iter().all(u8::is_ascii_digit) {
        return None;
    }
    *at += n;
    Some(d.iter().fold(0i64, |a, c| a * 10 + (c - b'0') as i64))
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
        assert_eq!(v.view().text("type"), "assistant");
        assert!(!v.view().flag("isSidechain"));
        assert!(matches!(v.view().raw("missing"), Val::Null));
    }

    #[test]
    fn names_are_applied_in_order_and_objects_merge() {
        let v =
            parse(br#"{"type":"a","TYPE":"b","type":null,"p":{"x":"1","y":"2"},"P":{"x":"3"}}"#)
                .unwrap();
        let w = v.view();
        assert_eq!(w.text("type"), "b");
        assert_eq!((w.obj("p").text("x"), w.obj("p").text("y")), ("3", "2"));
        let n = parse(br#"{"u":{"a":1},"u":null,"u":{"b":2}}"#).unwrap();
        assert_eq!(n.view().ptr("u").unwrap().int("a"), 0);
        assert!(parse(br#"{"u":{"a":1},"u":null}"#)
            .unwrap()
            .view()
            .ptr("u")
            .is_none());
    }

    #[test]
    fn parse_nested() {
        let v = parse(br#"{"message":{"model":"claude-opus-5-5"}}"#).unwrap();
        assert_eq!(v.view().obj("message").text("model"), "claude-opus-5-5");
    }
}
