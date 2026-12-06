//! JSON as `encoding/json` of Go 1.27, which builds the releases, writes it with
//! an indent of one space.

use std::fmt::Write;

pub enum Value<'a> {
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
        Value::Number(n) => {
            let _ = write!(out, "{n}");
        }
        Value::Text(s) => write_text(out, s),
        Value::List(items) => write_group(out, ['[', ']'], items.len(), depth, |out, i| {
            write_value(out, &items[i], depth + 1)
        }),
        Value::Object(members) => write_group(out, ['{', '}'], members.len(), depth, |out, i| {
            write_text(out, members[i].0.as_bytes());
            out.push_str(": ");
            write_value(out, &members[i].1, depth + 1);
        }),
    }
}

fn write_group(
    out: &mut String,
    ends: [char; 2],
    count: usize,
    depth: usize,
    mut item: impl FnMut(&mut String, usize),
) {
    out.push(ends[0]);
    for i in 0..count {
        if i > 0 {
            out.push(',');
        }
        out.push('\n');
        out.extend(std::iter::repeat_n(' ', depth + 1));
        item(out, i);
    }
    if count > 0 {
        out.push('\n');
        out.extend(std::iter::repeat_n(' ', depth));
    }
    out.push(ends[1]);
}

fn write_text(out: &mut String, s: &[u8]) {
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
