//! Enough of a JSON reader for the contract cases, so that the port needs no
//! outside crate. It stops the test on anything it does not understand.

// Each test program uses some of this reader and not the rest.
#![allow(dead_code)]

use std::collections::BTreeMap;
use std::ops::Index;

#[derive(Debug, PartialEq)]
pub enum Json {
    Null,
    Bool(bool),
    Number(i64),
    Text(String),
    List(Vec<Json>),
    Object(BTreeMap<String, Json>),
}

impl Json {
    pub fn text(&self) -> &str {
        match self {
            Json::Text(s) => s,
            Json::Null => "",
            other => panic!("not text: {other:?}"),
        }
    }
    pub fn bytes(&self) -> Vec<u8> {
        self.text().as_bytes().to_vec()
    }
    pub fn number(&self) -> i64 {
        match self {
            Json::Number(n) => *n,
            Json::Null => 0,
            other => panic!("not a number: {other:?}"),
        }
    }
    pub fn flag(&self) -> bool {
        match self {
            Json::Bool(b) => *b,
            Json::Null => false,
            other => panic!("not true or false: {other:?}"),
        }
    }
    pub fn list(&self) -> &[Json] {
        match self {
            Json::List(l) => l,
            Json::Null => &[],
            other => panic!("not a list: {other:?}"),
        }
    }
    pub fn object(&self) -> &BTreeMap<String, Json> {
        match self {
            Json::Object(o) => o,
            other => panic!("not an object: {other:?}"),
        }
    }
}

impl Index<&str> for Json {
    type Output = Json;
    fn index(&self, key: &str) -> &Json {
        self.object().get(key).unwrap_or(&Json::Null)
    }
}

pub fn parse(source: &str) -> Json {
    let mut chars: Vec<char> = source.chars().collect();
    chars.reverse();
    let value = value(&mut chars);
    skip(&mut chars);
    assert!(chars.is_empty(), "text after the value");
    value
}

fn skip(c: &mut Vec<char>) {
    while c.last().is_some_and(|c| c.is_ascii_whitespace()) {
        c.pop();
    }
}

fn next(c: &mut Vec<char>) -> char {
    c.pop().expect("the JSON ends early")
}

/// Reads the separator after a member: true when another follows.
fn more(c: &mut Vec<char>, end: char) -> bool {
    skip(c);
    match next(c) {
        ',' => true,
        e if e == end => false,
        other => panic!("unexpected {other:?}"),
    }
}

fn empty(c: &mut Vec<char>, end: char) -> bool {
    skip(c);
    c.last() == Some(&end) && c.pop().is_some()
}

fn value(c: &mut Vec<char>) -> Json {
    skip(c);
    match next(c) {
        '"' => Json::Text(string(c)),
        '[' => {
            let mut list = Vec::new();
            if !empty(c, ']') {
                loop {
                    list.push(value(c));
                    if !more(c, ']') {
                        break;
                    }
                }
            }
            Json::List(list)
        }
        '{' => {
            let mut object = BTreeMap::new();
            if !empty(c, '}') {
                loop {
                    skip(c);
                    assert_eq!(next(c), '"');
                    let key = string(c);
                    skip(c);
                    assert_eq!(next(c), ':');
                    object.insert(key, value(c));
                    if !more(c, '}') {
                        break;
                    }
                }
            }
            Json::Object(object)
        }
        first => {
            let mut word = String::from(first);
            while c
                .last()
                .is_some_and(|&c| c.is_ascii_alphanumeric() || c == '.')
            {
                word.push(next(c));
            }
            match word.as_str() {
                "null" => Json::Null,
                "true" => Json::Bool(true),
                "false" => Json::Bool(false),
                // A fraction is kept as written: no case reads one.
                n if n.contains('.') => Json::Text(n.to_owned()),
                n => Json::Number(n.parse().expect("a whole number")),
            }
        }
    }
}

fn unit(c: &mut Vec<char>) -> u16 {
    let hex: String = (0..4).map(|_| next(c)).collect();
    u16::from_str_radix(&hex, 16).expect("four hex digits")
}

fn string(c: &mut Vec<char>) -> String {
    let mut units: Vec<u16> = Vec::new();
    loop {
        let plain = match next(c) {
            '"' => break,
            '\\' => match next(c) {
                'u' => {
                    units.push(unit(c));
                    continue;
                }
                'b' => '\u{8}',
                'f' => '\u{c}',
                'n' => '\n',
                'r' => '\r',
                't' => '\t',
                same @ ('"' | '\\' | '/') => same,
                other => panic!("no such escape: {other:?}"),
            },
            control if control < ' ' => panic!("a control character in a string"),
            other => other,
        };
        units.extend_from_slice(plain.encode_utf16(&mut [0; 2]));
    }
    String::from_utf16(&units).expect("paired surrogates")
}
