//! Reading a session inventory: what it accepts and refuses, and which of the
//! discovered rows it admits. Port of `parseInventory`, `admitted` and the
//! identifier rules of `onboarding.go`. Only the fields these rules read are
//! modelled; a wrong type in any other field is not noticed here.

use std::collections::BTreeSet;

use crate::find::Target;

/// What was read of an inventory.
#[derive(Clone, Debug, Default)]
pub struct Inventory {
    /// The registered rows, then the discovered rows that are in use.
    pub seats: Vec<Target>,
    /// How many of `seats` were registered.
    pub registered: usize,
    pub discover: bool,
    pub follow: bool,
    pub found: Vec<Target>,
}

pub(crate) enum J {
    Null,
    Bool(bool),
    Num(String),
    Str(String),
    Arr(Vec<J>),
    Obj(Vec<(String, J)>),
}

struct P<'a> {
    s: &'a [u8],
    i: usize,
}

impl P<'_> {
    fn ws(&mut self) {
        while self.i < self.s.len() && matches!(self.s[self.i], b' ' | b'\t' | b'\n' | b'\r') {
            self.i += 1;
        }
    }
    fn eat(&mut self, w: &str) -> Result<(), String> {
        if self.s[self.i..].starts_with(w.as_bytes()) {
            self.i += w.len();
            Ok(())
        } else {
            Err("invalid JSON".into())
        }
    }
    fn value(&mut self, depth: usize) -> Result<J, String> {
        if depth > 10000 {
            return Err("nesting too deep".into());
        }
        self.ws();
        match self.s.get(self.i) {
            Some(b'n') => self.eat("null").map(|_| J::Null),
            Some(b't') => self.eat("true").map(|_| J::Bool(true)),
            Some(b'f') => self.eat("false").map(|_| J::Bool(false)),
            Some(b'"') => self.string().map(J::Str),
            Some(b'[') => {
                self.i += 1;
                let mut v = Vec::new();
                self.ws();
                if self.s.get(self.i) == Some(&b']') {
                    self.i += 1;
                    return Ok(J::Arr(v));
                }
                loop {
                    v.push(self.value(depth + 1)?);
                    self.ws();
                    match self.s.get(self.i) {
                        Some(b',') => self.i += 1,
                        Some(b']') => {
                            self.i += 1;
                            return Ok(J::Arr(v));
                        }
                        _ => return Err("invalid JSON".into()),
                    }
                }
            }
            Some(b'{') => {
                self.i += 1;
                let mut v = Vec::new();
                self.ws();
                if self.s.get(self.i) == Some(&b'}') {
                    self.i += 1;
                    return Ok(J::Obj(v));
                }
                loop {
                    self.ws();
                    if self.s.get(self.i) != Some(&b'"') {
                        return Err("invalid JSON".into());
                    }
                    let k = self.string()?;
                    self.ws();
                    self.eat(":")?;
                    v.push((k, self.value(depth + 1)?));
                    self.ws();
                    match self.s.get(self.i) {
                        Some(b',') => self.i += 1,
                        Some(b'}') => {
                            self.i += 1;
                            return Ok(J::Obj(v));
                        }
                        _ => return Err("invalid JSON".into()),
                    }
                }
            }
            Some(b'-' | b'0'..=b'9') => {
                let st = self.i;
                while self.i < self.s.len()
                    && matches!(
                        self.s[self.i],
                        b'-' | b'+' | b'.' | b'e' | b'E' | b'0'..=b'9'
                    )
                {
                    self.i += 1;
                }
                let t = std::str::from_utf8(&self.s[st..self.i]).unwrap_or("");
                // The JSON number grammar: no leading zeros, digits around a point.
                let b = t.strip_prefix('-').unwrap_or(t).as_bytes();
                let int_end = b
                    .iter()
                    .position(|c| !c.is_ascii_digit())
                    .unwrap_or(b.len());
                let ok = int_end > 0
                    && (b[0] != b'0' || int_end == 1)
                    && t.parse::<f64>().is_ok()
                    && !t.ends_with(['.', 'e', 'E', '+', '-'])
                    && !t.contains(".e")
                    && !t.contains(".E");
                if ok {
                    Ok(J::Num(t.to_string()))
                } else {
                    Err("invalid JSON".into())
                }
            }
            _ => Err("invalid JSON".into()),
        }
    }
    fn string(&mut self) -> Result<String, String> {
        self.i += 1;
        let mut out: Vec<u16> = Vec::new();
        loop {
            let c = *self.s.get(self.i).ok_or("invalid JSON")?;
            self.i += 1;
            match c {
                b'"' => return Ok(String::from_utf16_lossy(&out)),
                b'\\' => {
                    let e = *self.s.get(self.i).ok_or("invalid JSON")?;
                    self.i += 1;
                    let ch = match e {
                        b'"' => '"',
                        b'\\' => '\\',
                        b'/' => '/',
                        b'b' => '\u{8}',
                        b'f' => '\u{c}',
                        b'n' => '\n',
                        b'r' => '\r',
                        b't' => '\t',
                        b'u' => {
                            let h = self.s.get(self.i..self.i + 4).ok_or("invalid JSON")?;
                            let h = std::str::from_utf8(h).map_err(|_| "invalid JSON")?;
                            let n = u16::from_str_radix(h, 16).map_err(|_| "invalid JSON")?;
                            self.i += 4;
                            out.push(n);
                            continue;
                        }
                        _ => return Err("invalid JSON".into()),
                    };
                    out.push(ch as u16);
                }
                0..=0x1f => return Err("invalid JSON".into()),
                _ => {
                    // A run of UTF-8 bytes up to the next special one.
                    let st = self.i - 1;
                    while self.i < self.s.len()
                        && !matches!(self.s[self.i], b'"' | b'\\' | 0..=0x1f)
                    {
                        self.i += 1;
                    }
                    let t = String::from_utf8_lossy(&self.s[st..self.i]);
                    out.extend(t.encode_utf16());
                }
            }
        }
    }
}

pub(crate) fn parse_json(b: &[u8]) -> Result<J, String> {
    let mut p = P { s: b, i: 0 };
    let v = p.value(0)?;
    p.ws();
    if p.i != b.len() {
        return Err("invalid JSON".into());
    }
    Ok(v)
}

/// Whether a key names a field: equal without regard to case, the way
/// `encoding/json` folds, where U+017F is an `s` and the Kelvin sign a `k`.
fn names(key: &str, field: &str) -> bool {
    key.chars().count() == field.chars().count()
        && key.chars().zip(field.chars()).all(|(k, f)| {
            let k = match k {
                '\u{17f}' => 's',
                '\u{212a}' => 'k',
                c => c.to_ascii_lowercase(),
            };
            k == f.to_ascii_lowercase()
        })
}

/// The members a Go struct field takes, in the order written: every one of
/// them is decoded into the field, so the last that is not null wins and a
/// wrong type in any of them is an error.
fn members<'a>(o: &'a [(String, J)], field: &'a str) -> impl Iterator<Item = &'a J> {
    o.iter()
        .filter(move |(k, _)| names(k, field))
        .map(|(_, v)| v)
}

fn text(o: &[(String, J)], name: &str, cur: &str) -> Result<String, String> {
    let mut out = cur.to_string();
    for v in members(o, name) {
        match v {
            J::Null => {}
            J::Str(s) => out = s.clone(),
            _ => return Err(format!("{name} is not text")),
        }
    }
    Ok(out)
}

fn flag(o: &[(String, J)], name: &str) -> Result<bool, String> {
    flag_from(o, name, false)
}

fn flag_from(o: &[(String, J)], name: &str, cur: bool) -> Result<bool, String> {
    let mut out = cur;
    for v in members(o, name) {
        match v {
            J::Null => {}
            J::Bool(b) => out = *b,
            _ => return Err(format!("{name} is not true or false")),
        }
    }
    Ok(out)
}

fn whole(o: &[(String, J)], name: &str) -> Result<i64, String> {
    whole_from(o, name, 0)
}

fn whole_from(o: &[(String, J)], name: &str, cur: i64) -> Result<i64, String> {
    let mut out = cur;
    for v in members(o, name) {
        match v {
            J::Null => {}
            J::Num(n) => {
                out = n
                    .parse::<i64>()
                    .map_err(|_| format!("{name} is not a whole number"))?
            }
            _ => return Err(format!("{name} is not a number")),
        }
    }
    Ok(out)
}

fn fraction(o: &[(String, J)], name: &str) -> Result<f64, String> {
    let mut out = 0.0;
    for v in members(o, name) {
        match v {
            J::Null => {}
            J::Num(n) => {
                // A number too large for a float is an error, even when a later
                // member is fine.
                out = n.parse::<f64>().map_err(|_| "invalid fraction")?;
                if out.is_infinite() {
                    return Err(format!("{name} is out of range"));
                }
            }
            _ => return Err(format!("{name} is not a number")),
        }
    }
    Ok(out)
}

/// A row decoded onto what its slot already holds: a field the row does not
/// name keeps its value, and `null` leaves the row as it is.
fn target(j: &J, base: Target) -> Result<Target, String> {
    let o = match j {
        J::Null => return Ok(base),
        J::Obj(o) => o,
        _ => return Err("a row is not an object".into()),
    };
    Ok(Target {
        id: text(o, "id", &base.id)?,
        cli: text(o, "cli", &base.cli)?,
        host: text(o, "host", &base.host)?,
        pane: text(o, "pane", &base.pane)?,
        log: text(o, "log", &base.log.to_string_lossy())?.into(),
        process_name: text(o, "processname", &base.process_name)?,
        checkout: text(o, "checkout", &base.checkout)?,
        name: text(o, "name", &base.name)?,
        session: text(o, "session", &base.session)?,
        server: text(o, "tmux", &base.server)?,
        followed: flag_from(o, "followed", base.followed)?,
        window: whole_from(o, "window", base.window)?,
        ..base
    })
}

/// A list of rows as `encoding/json` fills a slice that is named more than
/// once: a later array is decoded onto the elements an earlier one left, `null`
/// and an empty array start the slice over.
fn rows(o: &[(String, J)], name: &str) -> Result<Option<Vec<Target>>, String> {
    let mut slots: Vec<Target> = Vec::new();
    let mut out = None;
    for v in members(o, name) {
        match v {
            J::Null => {
                slots.clear();
                out = None;
            }
            J::Arr(a) if a.is_empty() => {
                slots.clear();
                out = Some(Vec::new());
            }
            J::Arr(a) => {
                for (i, e) in a.iter().enumerate() {
                    let t = target(e, slots.get(i).cloned().unwrap_or_default())?;
                    if i < slots.len() {
                        slots[i] = t;
                    } else {
                        slots.push(t);
                    }
                }
                out = Some(slots[..a.len()].to_vec());
            }
            _ => return Err(format!("{name} is not a list")),
        }
    }
    Ok(out)
}

/// An identifier: 1 to 80 of letters, digits, underscore, dot and hyphen, and
/// not "." or "..".
pub fn valid_id(s: &str) -> bool {
    s != "."
        && s != ".."
        && (1..=80).contains(&s.len())
        && s.bytes()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, b'_' | b'.' | b'-'))
}

/// A harness is whatever runs a session. Any identifier is accepted.
pub fn valid_harness(s: &str) -> bool {
    s == "Claude Code" || valid_id(s)
}

/// `%` and digits only.
pub fn exact_pane(s: &str) -> bool {
    s.strip_prefix('%')
        .is_some_and(|d| !d.is_empty() && d.bytes().all(|c| c.is_ascii_digit()))
}

/// Which discovered rows are in use: none while discovery is off or following
/// keeps the list, and never one that a registered row contradicts.
pub fn admitted(seats: &[Target], found: &[Target], discover: bool, follow: bool) -> Vec<usize> {
    if !discover || follow {
        return Vec::new();
    }
    let mut ids: BTreeSet<&str> = seats.iter().map(|t| t.id.as_str()).collect();
    let mut panes: BTreeSet<(&str, &str)> = seats
        .iter()
        .map(|t| (t.host.as_str(), t.pane.as_str()))
        .collect();
    let mut use_ = Vec::new();
    for (i, t) in found.iter().enumerate() {
        let key = (t.host.as_str(), t.pane.as_str());
        if valid_id(&t.id)
            && valid_id(&t.host)
            && valid_harness(&t.cli)
            && exact_pane(&t.pane)
            && !ids.contains(t.id.as_str())
            && !panes.contains(&key)
        {
            ids.insert(&t.id);
            panes.insert(key);
            use_.push(i);
        }
    }
    use_
}

/// Reads an inventory, refusing what the collector refuses.
pub fn parse_inventory(b: &[u8]) -> Result<Inventory, String> {
    let root = parse_json(b)?;
    let o = match &root {
        J::Obj(o) => o,
        _ => return Err("an inventory is an object".into()),
    };
    let seats = rows(o, "seats")?;
    let sessions = rows(o, "sessions")?;
    let mut seats = match (seats, sessions) {
        (Some(_), Some(_)) => return Err("choose one session inventory key".into()),
        (Some(s), None) | (None, Some(s)) => s,
        (None, None) => Vec::new(),
    };
    let found = rows(o, foundkey())?.unwrap_or_default();
    let (discover, follow) = (flag(o, "discover")?, flag(o, "follow")?);
    let (tokens, idle) = (whole(o, "contexttokens")?, whole(o, "idleseconds")?);
    let (stale, loops, alert) = (
        whole(o, "staleseconds")?,
        whole(o, "loopsamples")?,
        whole(o, "alertseconds")?,
    );
    let fraction = fraction(o, "contextfraction")?;
    if tokens < 0
        || idle < 0
        || stale <= 0
        || fraction <= 0.0
        || fraction > 1.0
        || loops < 2
        || alert <= 0
    {
        return Err("invalid thresholds".into());
    }
    let mut seen = BTreeSet::new();
    let mut panes = BTreeSet::new();
    for t in &seats {
        let key = (t.host.clone(), t.pane.clone());
        if !exact_pane(&t.pane) || panes.contains(&key) {
            return Err(format!(
                "session {:?} needs a unique %N pane on its host",
                t.id
            ));
        }
        panes.insert(key);
        if !t.name.is_empty() && !valid_id(&t.name) {
            return Err("invalid session name".into());
        }
        if !valid_id(&t.id)
            || !valid_id(&t.host)
            || seen.contains(&t.id)
            || t.pane.is_empty()
            || !valid_harness(&t.cli)
        {
            return Err("invalid session configuration".into());
        }
        seen.insert(t.id.clone());
    }
    let registered = seats.len();
    for i in admitted(&seats.clone(), &found, discover, follow) {
        let mut t = found[i].clone();
        t.discovered = true;
        seats.push(t);
    }
    Ok(Inventory {
        seats,
        registered,
        discover,
        follow,
        found,
    })
}

fn foundkey() -> &'static str {
    "discovered"
}

/// The members of an object as a Go `map[string]json.RawMessage` holds them:
/// keys decoded, the text of each value as written, the last of a repeated key
/// kept, in the order of the keys.
fn raw_map(text: &str) -> Result<std::collections::BTreeMap<String, String>, String> {
    let mut p = P {
        s: text.as_bytes(),
        i: 0,
    };
    p.ws();
    let mut map = std::collections::BTreeMap::new();
    if p.s.get(p.i) == Some(&b'n') {
        p.eat("null")?;
    } else {
        p.eat("{")?;
        p.ws();
        if p.s.get(p.i) == Some(&b'}') {
            p.i += 1;
        } else {
            loop {
                p.ws();
                if p.s.get(p.i) != Some(&b'"') {
                    return Err("invalid JSON".into());
                }
                let k = p.string()?;
                p.ws();
                p.eat(":")?;
                p.ws();
                let st = p.i;
                p.value(0)?;
                map.insert(k, text[st..p.i].to_string());
                p.ws();
                match p.s.get(p.i) {
                    Some(b',') => p.i += 1,
                    Some(b'}') => {
                        p.i += 1;
                        break;
                    }
                    _ => return Err("invalid JSON".into()),
                }
            }
        }
    }
    p.ws();
    if p.i != p.s.len() {
        return Err("invalid JSON".into());
    }
    Ok(map)
}

/// A value's text with the white space outside strings dropped, and `<`, `>`,
/// `&`, U+2028 and U+2029 inside strings written as escapes: `json.Compact` as
/// `json.Marshal` calls it.
fn compact(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    let mut in_string = false;
    let mut escaped = false;
    for c in text.chars() {
        if in_string {
            match c {
                _ if escaped => {
                    escaped = false;
                    out.push(c);
                }
                '\\' => {
                    escaped = true;
                    out.push(c);
                }
                '"' => {
                    in_string = false;
                    out.push(c);
                }
                '<' | '>' | '&' | '\u{2028}' | '\u{2029}' => {
                    out.push_str(&format!("\\u{:04x}", c as u32));
                }
                _ => out.push(c),
            }
        } else if c == '"' {
            in_string = true;
            out.push(c);
        } else if !matches!(c, ' ' | '\t' | '\n' | '\r') {
            out.push(c);
        }
    }
    out
}

/// A map key or string as `json.Marshal` writes it.
fn quote(s: &str) -> String {
    let mut o = String::from("\"");
    for c in s.chars() {
        match c {
            '"' => o.push_str("\\\""),
            '\\' => o.push_str("\\\\"),
            '\n' => o.push_str("\\n"),
            '\r' => o.push_str("\\r"),
            '\t' => o.push_str("\\t"),
            '\u{8}' => o.push_str("\\b"),
            '\u{c}' => o.push_str("\\f"),
            c if (c as u32) < 0x20 || matches!(c, '<' | '>' | '&' | '\u{2028}' | '\u{2029}') => {
                o.push_str(&format!("\\u{:04x}", c as u32));
            }
            c => o.push(c),
        }
    }
    o.push('"');
    o
}

fn render_map(map: &std::collections::BTreeMap<String, String>) -> String {
    // Go sorts the keys as strings, byte by byte; a `String` orders the same way.
    let members: Vec<String> = map
        .iter()
        .map(|(k, v)| format!("{}:{}", quote(k), compact(v)))
        .collect();
    format!("{{{}}}", members.join(","))
}

/// `json.Indent` with two spaces, on text that is already compact.
fn indent(compact: &str) -> String {
    let mut out = String::new();
    let (mut depth, mut in_string, mut escaped) = (0usize, false, false);
    let b: Vec<char> = compact.chars().collect();
    let pad = |out: &mut String, d: usize| {
        out.push('\n');
        out.extend(std::iter::repeat_n(' ', d * 2));
    };
    let mut i = 0;
    while i < b.len() {
        let c = b[i];
        if in_string {
            out.push(c);
            if escaped {
                escaped = false;
            } else if c == '\\' {
                escaped = true;
            } else if c == '"' {
                in_string = false;
            }
        } else {
            match c {
                '"' => {
                    in_string = true;
                    out.push(c);
                }
                '{' | '[' => {
                    out.push(c);
                    if matches!(b.get(i + 1), Some('}' | ']')) {
                        out.push(b[i + 1]);
                        i += 1;
                    } else {
                        depth += 1;
                        pad(&mut out, depth);
                    }
                }
                '}' | ']' => {
                    depth = depth.saturating_sub(1);
                    pad(&mut out, depth);
                    out.push(c);
                }
                ',' => {
                    out.push(c);
                    pad(&mut out, depth);
                }
                ':' => out.push_str(": "),
                _ => out.push(c),
            }
        }
        i += 1;
    }
    out
}

/// Renders an inventory, and refuses to produce one that would not load. `raw`
/// is the inventory's object, `rows` the array of rows that goes under `key`.
pub fn write_rows(raw: &str, key: &str, rows: &str) -> Result<Vec<u8>, String> {
    let mut map = raw_map(raw)?;
    let rows_text = {
        let mut p = P {
            s: rows.as_bytes(),
            i: 0,
        };
        p.ws();
        let text = if p.s.get(p.i) == Some(&b'n') {
            p.eat("null")?;
            "null".to_string()
        } else {
            p.eat("[")?;
            p.ws();
            let mut items = Vec::new();
            if p.s.get(p.i) == Some(&b']') {
                p.i += 1;
            } else {
                loop {
                    p.ws();
                    let st = p.i;
                    p.value(0)?;
                    items.push(render_map(&raw_map(&rows[st..p.i])?));
                    p.ws();
                    match p.s.get(p.i) {
                        Some(b',') => p.i += 1,
                        Some(b']') => {
                            p.i += 1;
                            break;
                        }
                        _ => return Err("invalid JSON".into()),
                    }
                }
            }
            format!("[{}]", items.join(","))
        };
        p.ws();
        if p.i != p.s.len() {
            return Err("invalid JSON".into());
        }
        text
    };
    map.insert(key.to_string(), rows_text);
    let out = indent(&render_map(&map));
    parse_inventory(out.as_bytes())?;
    Ok((out + "\n").into_bytes())
}

/// What an empty inventory holds: the text a missing file is offered.
pub const EMPTY_INVENTORY: &str = "{\"sessions\":[],\"staleSeconds\":300,\"contextFraction\":0.85,\"loopSamples\":6,\"alertSeconds\":120}\n";

/// Serialises first start and registrations, and replaces the inventory on its
/// own filesystem. `edit` is given what the file holds, or the empty inventory
/// when there is none, and returns the new text, or `None` for no change.
pub fn edit_inventory(
    path: &std::path::Path,
    edit: impl FnOnce(&[u8]) -> Result<Option<Vec<u8>>, String>,
) -> Result<(), String> {
    use std::io::Write;
    use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt, PermissionsExt};
    let io = |e: std::io::Error| e.to_string();
    let dir = match path.parent() {
        Some(d) if !d.as_os_str().is_empty() => d,
        _ => std::path::Path::new("."),
    };
    std::fs::DirBuilder::new()
        .recursive(true)
        .mode(0o700)
        .create(dir)
        .map_err(io)?;
    let mut lock_name = path.as_os_str().to_owned();
    lock_name.push(".lock");
    let lock = std::fs::OpenOptions::new()
        .create(true)
        .truncate(false)
        .read(true)
        .write(true)
        .mode(0o600)
        .open(&lock_name)
        .map_err(io)?;
    lock.lock().map_err(io)?;
    let (current, missing) = match std::fs::read(path) {
        Ok(b) => (b, false),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
            (EMPTY_INVENTORY.as_bytes().to_vec(), true)
        }
        Err(e) => return Err(io(e)),
    };
    // A shared inventory keeps its permissions, so its reader can still read it.
    let mode = std::fs::metadata(path)
        .map(|m| m.permissions().mode() & 0o777)
        .unwrap_or(0o600);
    let next = match edit(&current)? {
        Some(n) => n,
        None if missing => current,
        None => return Ok(()),
    };
    let tmp = dir.join(format!(
        ".sessions-{}-{}",
        std::process::id(),
        std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map_or(0, |d| d.as_nanos())
    ));
    let written = (|| -> std::io::Result<()> {
        let mut f = std::fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(&tmp)?;
        f.set_permissions(std::fs::Permissions::from_mode(mode))?;
        f.write_all(&next)?;
        f.sync_all()
    })();
    let done = written.and_then(|()| std::fs::rename(&tmp, path));
    if done.is_err() {
        let _ = std::fs::remove_file(&tmp);
    }
    done.map_err(io)
}
