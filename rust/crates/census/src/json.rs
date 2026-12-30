//! JSON as `encoding/json` of Go 1.27, which builds the releases, writes it with
//! an indent of one space.

use std::fmt::Write;

pub enum Value<'a> {
    /// Written only by the census command, which the other users of this source
    /// do not have.
    #[allow(dead_code)]
    Null,
    Bool(bool),
    Number(i64),
    Text(&'a [u8]),
    List(Vec<Value<'a>>),
    Object(Vec<(&'static str, Value<'a>)>),
}

/// The value and a final newline.
pub fn encode(value: &Value) -> Vec<u8> {
    let mut out = String::new();
    write_value(&mut out, value, 0);
    out.push('\n');
    out.into_bytes()
}

fn write_value(out: &mut String, value: &Value, depth: usize) {
    match value {
        Value::Null => out.push_str("null"),
        Value::Bool(b) => out.push_str(if *b { "true" } else { "false" }),
        Value::Number(n) => {
            let _ = write!(out, "{n}");
        }
        Value::Text(s) => write_text(out, s),
        Value::List(items) => write_group(out, ['[', ']'], items.len(), depth, 1, |out, i| {
            write_value(out, &items[i], depth + 1)
        }),
        Value::Object(members) => {
            write_group(out, ['{', '}'], members.len(), depth, 1, |out, i| {
                write_text(out, members[i].0.as_bytes());
                out.push_str(": ");
                write_value(out, &members[i].1, depth + 1);
            })
        }
    }
}

fn write_group(
    out: &mut String,
    ends: [char; 2],
    count: usize,
    depth: usize,
    step: usize,
    mut item: impl FnMut(&mut String, usize),
) {
    out.push(ends[0]);
    for i in 0..count {
        if i > 0 {
            out.push(',');
        }
        out.push('\n');
        out.extend(std::iter::repeat_n(' ', (depth + 1) * step));
        item(out, i);
    }
    if count > 0 {
        out.push('\n');
        out.extend(std::iter::repeat_n(' ', depth * step));
    }
    out.push(ends[1]);
}

pub(crate) fn write_text(out: &mut String, s: &[u8]) {
    out.push('"');
    for chunk in s.utf8_chunks() {
        for c in chunk.valid().chars() {
            match c {
                '"' => out.push_str("\\\""),
                '\\' => out.push_str("\\\\"),
                '\u{8}' => out.push_str("\\b"),
                '\u{c}' => out.push_str("\\f"),
                '\n' => out.push_str("\\n"),
                '\r' => out.push_str("\\r"),
                '\t' => out.push_str("\\t"),
                '<' | '>' | '&' | '\u{2028}' | '\u{2029}' | '\0'..='\u{1f}' => {
                    let _ = write!(out, "\\u{:04x}", u32::from(c));
                }
                _ => out.push(c),
            }
        }
        // One replacement character, itself, for each byte that is not UTF-8.
        out.extend(std::iter::repeat_n('\u{fffd}', chunk.invalid().len()));
    }
    out.push('"');
}

/// A value as read, written again with an indent of two spaces, as an
/// inventory is: its order and its numbers as they were, its strings as Go
/// writes them.
#[allow(dead_code)]
pub fn rewrite(value: &Read) -> Vec<u8> {
    let mut out = String::new();
    write_read(&mut out, value, 0);
    out.push('\n');
    out.into_bytes()
}

#[allow(dead_code)]
fn write_read(out: &mut String, value: &Read, depth: usize) {
    match value {
        Read::Null => out.push_str("null"),
        Read::Bool(b) => out.push_str(if *b { "true" } else { "false" }),
        Read::Number(n) => out.push_str(n),
        Read::Text(s) => write_text(out, s.as_bytes()),
        Read::List(items) => write_group(out, ['[', ']'], items.len(), depth, 2, |out, i| {
            write_read(out, &items[i], depth + 1)
        }),
        Read::Object(members) => write_group(out, ['{', '}'], members.len(), depth, 2, |out, i| {
            write_text(out, members[i].0.as_bytes());
            out.push_str(": ");
            write_read(out, &members[i].1, depth + 1);
        }),
    }
}

/// A value read from outside.
#[derive(Debug)]
pub enum Read {
    Null,
    /// Read by the passkey checks, which build this source.
    #[allow(dead_code)]
    Bool(bool),
    /// As written, so that whoever reads it says what a number may be.
    Number(String),
    Text(String),
    List(Vec<Read>),
    Object(Vec<(String, Read)>),
}

/// Lists and objects within one another.
const DEPTH: u32 = 100;

/// One JSON value and nothing after it. Stricter than Go's `encoding/json` where
/// Go mends what it reads: the text must be UTF-8 and every surrogate paired.
pub fn decode(source: &[u8]) -> Result<Read, String> {
    let text = std::str::from_utf8(source).map_err(|_| "not UTF-8")?;
    let mut d = Decoder { rest: text };
    let value = d.value(0)?;
    d.space();
    if d.rest.is_empty() {
        Ok(value)
    } else {
        Err("text after the value".into())
    }
}

struct Decoder<'a> {
    rest: &'a str,
}

impl Decoder<'_> {
    fn space(&mut self) {
        self.rest = self.rest.trim_start_matches([' ', '\t', '\n', '\r']);
    }

    fn next(&mut self) -> Result<char, String> {
        let c = self.rest.chars().next().ok_or("the text ends early")?;
        self.rest = &self.rest[c.len_utf8()..];
        Ok(c)
    }

    fn eat(&mut self, word: &str) -> bool {
        match self.rest.strip_prefix(word) {
            Some(rest) => {
                self.rest = rest;
                true
            }
            None => false,
        }
    }

    /// Whether the list or object ends here; if not, a comma leads on.
    fn closed(&mut self, close: &str, first: bool) -> Result<bool, String> {
        self.space();
        if self.eat(close) {
            return Ok(true);
        }
        if !first && !self.eat(",") {
            return Err("a comma is missing".into());
        }
        self.space();
        Ok(false)
    }

    fn value(&mut self, depth: u32) -> Result<Read, String> {
        if depth > DEPTH {
            return Err("nested too deeply".into());
        }
        self.space();
        if self.eat("null") {
            Ok(Read::Null)
        } else if self.eat("true") {
            Ok(Read::Bool(true))
        } else if self.eat("false") {
            Ok(Read::Bool(false))
        } else if self.eat("\"") {
            Ok(Read::Text(self.text()?))
        } else if self.eat("[") {
            let mut list = Vec::new();
            while !self.closed("]", list.is_empty())? {
                list.push(self.value(depth + 1)?);
            }
            Ok(Read::List(list))
        } else if self.eat("{") {
            let mut fields = Vec::new();
            while !self.closed("}", fields.is_empty())? {
                if !self.eat("\"") {
                    return Err("a name is missing".into());
                }
                let name = self.text()?;
                self.space();
                if !self.eat(":") {
                    return Err("a colon is missing".into());
                }
                fields.push((name, self.value(depth + 1)?));
            }
            Ok(Read::Object(fields))
        } else {
            self.number()
        }
    }

    fn digits(&mut self) -> usize {
        let after = self.rest.trim_start_matches(|c: char| c.is_ascii_digit());
        let n = self.rest.len() - after.len();
        self.rest = after;
        n
    }

    fn number(&mut self) -> Result<Read, String> {
        let from = self.rest;
        let bad = || String::from("not a value");
        self.eat("-");
        if !self.eat("0") && self.digits() == 0 {
            return Err(bad());
        }
        if self.eat(".") && self.digits() == 0 {
            return Err(bad());
        }
        if self.eat("e") || self.eat("E") {
            let _ = self.eat("+") || self.eat("-");
            if self.digits() == 0 {
                return Err(bad());
            }
        }
        Ok(Read::Number(from[..from.len() - self.rest.len()].into()))
    }

    fn unit(&mut self) -> Result<u32, String> {
        let hex = self
            .rest
            .get(..4)
            .filter(|h| h.bytes().all(|b| b.is_ascii_hexdigit()))
            .ok_or("a bad \\u escape")?;
        self.rest = &self.rest[4..];
        u32::from_str_radix(hex, 16).map_err(|e| e.to_string())
    }

    /// The rest of a string whose opening quote is read.
    fn text(&mut self) -> Result<String, String> {
        let mut out = String::new();
        loop {
            out.push(match self.next()? {
                '"' => return Ok(out),
                '\\' => match self.next()? {
                    c @ ('"' | '\\' | '/') => c,
                    'b' => '\u{8}',
                    'f' => '\u{c}',
                    'n' => '\n',
                    'r' => '\r',
                    't' => '\t',
                    'u' => {
                        let mut code = self.unit()?;
                        if (0xd800..0xdc00).contains(&code) && self.eat("\\u") {
                            let low = self.unit()?;
                            if !(0xdc00..0xe000).contains(&low) {
                                return Err("an unpaired surrogate".into());
                            }
                            code = 0x10000 + ((code - 0xd800) << 10) + (low - 0xdc00);
                        }
                        char::from_u32(code).ok_or("an unpaired surrogate")?
                    }
                    _ => return Err("a bad escape".into()),
                },
                c if c < ' ' => return Err("a control character in a string".into()),
                c => c,
            });
        }
    }
}

/// An object's fields under the names Go would give them: it takes any case,
/// with the long s and the Kelvin sign. A name twice is refused, where Go
/// merges the two.
pub fn fields<'a>(value: &'a Read, names: &[&str]) -> Result<Vec<Option<&'a Read>>, String> {
    let mut found = vec![None; names.len()];
    let pairs = match value {
        Read::Null => return Ok(found),
        Read::Object(pairs) => pairs,
        _ => return Err("not an object".into()),
    };
    for (key, value) in pairs {
        let key = key.replace('\u{17f}', "s").replace('\u{212a}', "k");
        if let Some(i) = names.iter().position(|n| key.eq_ignore_ascii_case(n)) {
            if found[i].replace(value).is_some() {
                return Err(format!("{} twice", names[i]));
            }
        }
    }
    Ok(found)
}
