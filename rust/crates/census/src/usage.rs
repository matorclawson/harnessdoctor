//! What a session's transcript lines say of its turns. This is the port of
//! `parseUsage` in `collect.go`, with the parts of Go that it leans on: the
//! reading of a line as `encoding/json` reads it into a struct, and the time
//! as `time.Parse` reads RFC 3339. `contracts/v1/collector/usage-record.json`
//! holds the cases both must pass.

/// The most the Go scanner allows containers to nest.
const MAX_DEPTH: usize = 10_000;

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Usage {
    pub tokens: i64,
    pub at: i64,
    /// Milliseconds from a prompt to its reply.
    pub latency: i64,
    /// Milliseconds since the epoch of a prompt not yet answered.
    pub turn_start: i64,
    pub model: String,
    pub effort: String,
    pub version: String,
    pub model_at: i64,
    pub model_since: i64,
    pub model_open: bool,
}

impl Usage {
    /// A record at a time names the model and reasoning level of a turn.
    /// `model_since` is when the unbroken run of that pair began, as far as this
    /// reading saw: `model_open` says it may have begun before.
    fn ran(&mut self, model: String, effort: String, at: i64) {
        if self.model_at == 0 {
            self.model_open = self.model_open || !self.model.is_empty();
            self.model_since = at;
        } else if self.model != model || self.effort != effort {
            self.model_open = false;
            self.model_since = at;
        }
        self.model = model;
        self.effort = effort;
        self.model_at = at;
    }
}

/// Reads one transcript line of the harness `cli` ("Codex" or "Claude Code")
/// into `u`, and the context window it names into `window`.
pub fn parse_usage(line: &[u8], cli: &str, u: &mut Usage, window: &mut i64) {
    let Some(v) = decode(line) else { return };
    let Some((sec, nsec)) = parse_time(&v.timestamp) else {
        return;
    };
    let milli = sec.wrapping_mul(1000).wrapping_add(nsec / 1_000_000);
    let codex = cli == "Codex";
    let claude = cli == "Claude Code";
    let (kind, payload) = (v.kind.as_str(), v.payload_kind.as_str());
    if codex && kind == "session_meta" {
        u.version = matching(&v.cli_version, version_ok);
        return;
    }
    if codex && kind == "turn_context" {
        let model = matching(&v.payload_model, model_ok);
        if !model.is_empty() {
            u.ran(model, matching(&v.payload_effort, effort_ok), sec);
        }
        return;
    }
    if codex && kind == "event_msg" && payload == "thread_settings_applied" {
        let model = matching(&v.settings_model, model_ok);
        if !model.is_empty() {
            u.ran(model, matching(&v.settings_effort, effort_ok), sec);
        }
        return;
    }
    if codex && kind == "event_msg" && payload == "task_started" || claude && kind == "user" {
        u.turn_start = milli;
        return;
    }
    if codex && kind == "event_msg" && payload == "task_complete" {
        if u.turn_start > 0 && milli >= u.turn_start {
            u.latency = milli - u.turn_start;
        }
        u.turn_start = 0;
        return;
    }
    let n;
    if codex {
        let Some(last) = v
            .last
            .filter(|_| kind == "event_msg" && payload == "token_count")
        else {
            return;
        };
        n = last.input;
        if v.window > 0 {
            *window = v.window;
        }
    } else if claude {
        let Some(x) = v.usage.filter(|_| kind == "assistant") else {
            return;
        };
        if v.sidechain || v.message_model == "<synthetic>" {
            return;
        }
        if !v.message_model.is_empty() {
            *window = claude_window(&v.message_model);
            let model = matching(&v.message_model, model_ok);
            if !model.is_empty() {
                u.ran(model, matching(&v.effort, effort_ok), sec);
                u.version = matching(&v.version, version_ok);
            }
        }
        n = x.input.wrapping_add(x.creation).wrapping_add(x.cached);
    } else {
        return;
    }
    if claude && u.turn_start > 0 && milli >= u.turn_start {
        u.latency = milli - u.turn_start;
        u.turn_start = 0;
    }
    if n < 0 {
        return;
    }
    u.at = sec;
    u.tokens = n;
}

fn matching(v: &str, ok: fn(&[u8]) -> bool) -> String {
    if ok(v.as_bytes()) {
        v.to_string()
    } else {
        String::new()
    }
}

/// `^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,63}$`
fn model_ok(v: &[u8]) -> bool {
    shaped(
        v,
        64,
        |c| c.is_ascii_alphanumeric(),
        |c| c.is_ascii_alphanumeric() || b"._:/[]-".contains(&c),
    )
}

/// `^[a-z][a-z_-]{0,15}$`
fn effort_ok(v: &[u8]) -> bool {
    shaped(
        v,
        16,
        |c| c.is_ascii_lowercase(),
        |c| c.is_ascii_lowercase() || c == b'_' || c == b'-',
    )
}

/// `^[0-9][0-9A-Za-z.+-]{0,31}$`
fn version_ok(v: &[u8]) -> bool {
    shaped(
        v,
        32,
        |c| c.is_ascii_digit(),
        |c| c.is_ascii_alphanumeric() || b".+-".contains(&c),
    )
}

fn shaped(v: &[u8], most: usize, first: fn(u8) -> bool, rest: fn(u8) -> bool) -> bool {
    match v.split_first() {
        Some((&c, tail)) => first(c) && tail.len() < most && tail.iter().all(|&c| rest(c)),
        None => false,
    }
}

/// The context windows of the models Claude Code names in a transcript, which
/// records no window itself. A model not listed has none shown.
fn claude_window(model: &str) -> i64 {
    let bytes = model.as_bytes();
    let name = match bytes.len().checked_sub(9) {
        Some(at)
            if bytes[at..].starts_with(b"-20")
                && bytes[at + 3..].iter().all(u8::is_ascii_digit) =>
        {
            &model[..at]
        }
        _ => model,
    };
    match name {
        "claude-fable-5-2" | "claude-fable-5-1" | "claude-fable-5" | "claude-mythos-5-2"
        | "claude-mythos-5-1" | "claude-opus-5-5" | "claude-opus-5" | "claude-opus-4-8"
        | "claude-opus-4-7" | "claude-opus-4-6" | "claude-sonnet-5-5" | "claude-sonnet-5"
        | "claude-sonnet-4-6" | "claude-haiku-5-5" => 1_000_000,
        "claude-haiku-4-5" => 200_000,
        _ => 0,
    }
}

#[derive(Default)]
struct Counts {
    input: i64,
    cached: i64,
    creation: i64,
}

/// The members of a line that are read, as the Go struct `usageLine` names them.
#[derive(Default)]
struct Line {
    kind: String,
    timestamp: String,
    version: String,
    effort: String,
    payload_kind: String,
    payload_model: String,
    payload_effort: String,
    settings_model: String,
    settings_effort: String,
    cli_version: String,
    last: Option<Counts>,
    window: i64,
    sidechain: bool,
    message_model: String,
    usage: Option<Counts>,
}

/// `json.Unmarshal` of a line into `Line`, or nothing where Go reports an
/// error: text that is not JSON, or a member of a kind its field cannot hold.
fn decode(line: &[u8]) -> Option<Line> {
    if !valid(line) {
        return None;
    }
    let mut r = Reader { b: line, i: 0 };
    let mut v = Line::default();
    r.ws();
    if r.peek() != b'{' {
        return None;
    }
    r.object(&mut |r, key| match key {
        k if named(k, "type") => set_text(r, &mut v.kind),
        k if named(k, "timestamp") => set_text(r, &mut v.timestamp),
        k if named(k, "version") => set_text(r, &mut v.version),
        k if named(k, "effort") => set_text(r, &mut v.effort),
        k if named(k, "issidechain") => set_flag(r, &mut v.sidechain),
        k if named(k, "payload") => r.record(&mut |r, key| match key {
            k if named(k, "type") => set_text(r, &mut v.payload_kind),
            k if named(k, "model") => set_text(r, &mut v.payload_model),
            k if named(k, "effort") => set_text(r, &mut v.payload_effort),
            k if named(k, "cli_version") => set_text(r, &mut v.cli_version),
            k if named(k, "thread_settings") => r.record(&mut |r, key| match key {
                k if named(k, "model") => set_text(r, &mut v.settings_model),
                k if named(k, "reasoning_effort") => set_text(r, &mut v.settings_effort),
                _ => r.skip(),
            }),
            k if named(k, "info") => r.record(&mut |r, key| match key {
                k if named(k, "last_token_usage") => counts(r, &mut v.last),
                k if named(k, "model_context_window") => set_number(r, &mut v.window),
                _ => r.skip(),
            }),
            _ => r.skip(),
        }),
        k if named(k, "message") => r.record(&mut |r, key| match key {
            k if named(k, "model") => set_text(r, &mut v.message_model),
            k if named(k, "usage") => counts(r, &mut v.usage),
            _ => r.skip(),
        }),
        _ => r.skip(),
    })?;
    Some(v)
}

fn counts(r: &mut Reader, into: &mut Option<Counts>) -> Option<()> {
    if r.null() {
        *into = None;
        return Some(());
    }
    let c = into.get_or_insert_with(Counts::default);
    r.record(&mut |r, key| match key {
        k if named(k, "input_tokens") => set_number(r, &mut c.input),
        k if named(k, "cache_read_input_tokens") => set_number(r, &mut c.cached),
        k if named(k, "cache_creation_input_tokens") => set_number(r, &mut c.creation),
        _ => r.skip(),
    })
}

/// Whether a key names a field: exactly, or as `encoding/json` folds case,
/// which for these names takes the long s and the Kelvin sign for letters.
fn named(key: &str, name: &str) -> bool {
    key == name
        || key.chars().count() == name.chars().count()
            && key.chars().zip(name.chars()).all(|(k, n)| match k {
                '\u{17f}' => n == 's',
                '\u{212a}' => n == 'k',
                _ => k.to_ascii_lowercase() == n,
            })
}

fn set_text(r: &mut Reader, into: &mut String) -> Option<()> {
    match r.peek() {
        b'"' => *into = r.string(),
        b'n' => r.literal(),
        _ => return None,
    }
    Some(())
}

fn set_flag(r: &mut Reader, into: &mut bool) -> Option<()> {
    match r.peek() {
        b't' => *into = true,
        b'f' => *into = false,
        b'n' => {}
        _ => return None,
    }
    r.literal();
    Some(())
}

fn set_number(r: &mut Reader, into: &mut i64) -> Option<()> {
    if r.peek() == b'n' {
        r.literal();
        return Some(());
    }
    let start = r.i;
    r.number();
    let token = &r.b[start..r.i];
    let digits = token.strip_prefix(b"-").unwrap_or(token);
    if !digits.first().is_some_and(u8::is_ascii_digit) || !digits.iter().all(u8::is_ascii_digit) {
        return None;
    }
    *into = std::str::from_utf8(token).ok()?.parse().ok()?;
    Some(())
}

/// A cursor over text that `valid` has accepted.
struct Reader<'a> {
    b: &'a [u8],
    i: usize,
}

impl Reader<'_> {
    fn peek(&self) -> u8 {
        self.b[self.i]
    }

    fn ws(&mut self) {
        while matches!(self.b.get(self.i), Some(b' ' | b'\t' | b'\r' | b'\n')) {
            self.i += 1;
        }
    }

    fn literal(&mut self) {
        while self.b.get(self.i).is_some_and(u8::is_ascii_lowercase) {
            self.i += 1;
        }
    }

    fn number(&mut self) {
        while self
            .b
            .get(self.i)
            .is_some_and(|c| b"+-.eE0123456789".contains(c))
        {
            self.i += 1;
        }
    }

    /// Whether the value is `null`, which is then passed over.
    fn null(&mut self) -> bool {
        let null = self.peek() == b'n';
        if null {
            self.literal();
        }
        null
    }

    /// A member that is a struct: an object, or `null` for no change.
    fn record(&mut self, field: &mut dyn FnMut(&mut Self, &str) -> Option<()>) -> Option<()> {
        match self.peek() {
            b'{' => self.object(field),
            b'n' => {
                self.literal();
                Some(())
            }
            _ => None,
        }
    }

    fn object(&mut self, field: &mut dyn FnMut(&mut Self, &str) -> Option<()>) -> Option<()> {
        self.i += 1;
        self.ws();
        if self.peek() == b'}' {
            self.i += 1;
            return Some(());
        }
        loop {
            let key = self.string();
            self.ws();
            self.i += 1; // the colon
            self.ws();
            field(self, &key)?;
            self.ws();
            let end = self.peek() == b'}';
            self.i += 1;
            if end {
                return Some(());
            }
            self.ws();
        }
    }

    /// Passes over any value.
    fn skip(&mut self) -> Option<()> {
        let mut depth = 0usize;
        loop {
            match self.peek() {
                b'"' => {
                    self.string();
                }
                b'{' | b'[' => {
                    depth += 1;
                    self.i += 1;
                }
                b'}' | b']' => {
                    depth -= 1;
                    self.i += 1;
                }
                b',' | b':' | b' ' | b'\t' | b'\r' | b'\n' => self.i += 1,
                _ => {
                    while !matches!(
                        self.peek(),
                        b',' | b'}' | b']' | b' ' | b'\t' | b'\r' | b'\n'
                    ) {
                        self.i += 1;
                    }
                }
            }
            if depth == 0 {
                return Some(());
            }
        }
    }

    /// A string as Go decodes it: an escape is its character, a surrogate
    /// that has no partner or a byte that is not UTF-8 is U+FFFD.
    fn string(&mut self) -> String {
        let mut raw = Vec::new();
        self.i += 1;
        loop {
            let c = self.b[self.i];
            self.i += 1;
            match c {
                b'"' => break,
                b'\\' => {
                    let e = self.b[self.i];
                    self.i += 1;
                    match e {
                        b'b' => raw.push(8),
                        b'f' => raw.push(12),
                        b'n' => raw.push(b'\n'),
                        b'r' => raw.push(b'\r'),
                        b't' => raw.push(b'\t'),
                        b'u' => {
                            let mut c = self.hex4();
                            if (0xd800..0xdc00).contains(&c) && self.b[self.i..].starts_with(b"\\u")
                            {
                                let save = self.i;
                                self.i += 2;
                                let low = self.hex4();
                                if (0xdc00..0xe000).contains(&low) {
                                    c = 0x10000 + ((c - 0xd800) << 10) + (low - 0xdc00);
                                } else {
                                    self.i = save;
                                }
                            }
                            let ch = char::from_u32(c).unwrap_or('\u{fffd}');
                            raw.extend_from_slice(ch.encode_utf8(&mut [0; 4]).as_bytes());
                        }
                        other => raw.push(other),
                    }
                }
                _ => raw.push(c),
            }
        }
        utf8(&raw)
    }

    fn hex4(&mut self) -> u32 {
        let c = std::str::from_utf8(&self.b[self.i..self.i + 4])
            .ok()
            .and_then(|h| u32::from_str_radix(h, 16).ok())
            .unwrap_or(0xfffd);
        self.i += 4;
        c
    }
}

/// Text with each byte that is not UTF-8 made U+FFFD, as Go does.
fn utf8(mut raw: &[u8]) -> String {
    let mut out = String::new();
    loop {
        match std::str::from_utf8(raw) {
            Ok(s) => {
                out.push_str(s);
                return out;
            }
            Err(e) => {
                let (good, rest) = raw.split_at(e.valid_up_to());
                out.push_str(std::str::from_utf8(good).unwrap_or_default());
                out.push('\u{fffd}');
                raw = &rest[1..];
            }
        }
    }
}

/// Whether the text is one JSON value and white space, as the Go scanner
/// reads it. It keeps no recursion, since the nesting may be ten thousand deep.
fn valid(b: &[u8]) -> bool {
    let mut i = 0;
    let mut open: Vec<u8> = Vec::new();
    let ws = |i: &mut usize| {
        while matches!(b.get(*i), Some(b' ' | b'\t' | b'\r' | b'\n')) {
            *i += 1;
        }
    };
    loop {
        // A value.
        ws(&mut i);
        match b.get(i) {
            Some(b'{') => {
                open.push(b'{');
                if open.len() > MAX_DEPTH {
                    return false;
                }
                i += 1;
                ws(&mut i);
                if b.get(i) == Some(&b'}') {
                    open.pop();
                    i += 1;
                } else if !member(b, &mut i) {
                    return false;
                } else {
                    continue;
                }
            }
            Some(b'[') => {
                open.push(b'[');
                if open.len() > MAX_DEPTH {
                    return false;
                }
                i += 1;
                ws(&mut i);
                if b.get(i) == Some(&b']') {
                    open.pop();
                    i += 1;
                } else {
                    continue;
                }
            }
            Some(b'"') => {
                if !text(b, &mut i) {
                    return false;
                }
            }
            Some(b'-' | b'0'..=b'9') => {
                if !number(b, &mut i) {
                    return false;
                }
            }
            Some(b't') if b[i..].starts_with(b"true") => i += 4,
            Some(b'f') if b[i..].starts_with(b"false") => i += 5,
            Some(b'n') if b[i..].starts_with(b"null") => i += 4,
            _ => return false,
        }
        // What follows a value.
        loop {
            ws(&mut i);
            let Some(&top) = open.last() else {
                return i == b.len();
            };
            match (top, b.get(i)) {
                (b'[', Some(b',')) => {
                    i += 1;
                    break;
                }
                (b'{', Some(b',')) => {
                    i += 1;
                    ws(&mut i);
                    if !member(b, &mut i) {
                        return false;
                    }
                    break;
                }
                (b'[', Some(b']')) | (b'{', Some(b'}')) => {
                    open.pop();
                    i += 1;
                }
                _ => return false,
            }
        }
    }
}

/// A key and its colon.
fn member(b: &[u8], i: &mut usize) -> bool {
    if b.get(*i) != Some(&b'"') || !text(b, i) {
        return false;
    }
    while matches!(b.get(*i), Some(b' ' | b'\t' | b'\r' | b'\n')) {
        *i += 1;
    }
    if b.get(*i) != Some(&b':') {
        return false;
    }
    *i += 1;
    true
}

fn text(b: &[u8], i: &mut usize) -> bool {
    *i += 1;
    loop {
        match b.get(*i) {
            Some(b'"') => {
                *i += 1;
                return true;
            }
            Some(b'\\') => match b.get(*i + 1) {
                Some(b'"' | b'\\' | b'/' | b'b' | b'f' | b'n' | b'r' | b't') => *i += 2,
                Some(b'u')
                    if b.get(*i + 2..*i + 6)
                        .is_some_and(|h| h.iter().all(u8::is_ascii_hexdigit)) =>
                {
                    *i += 6
                }
                _ => return false,
            },
            Some(&c) if c >= 0x20 => *i += 1,
            _ => return false,
        }
    }
}

fn number(b: &[u8], i: &mut usize) -> bool {
    let digits = |i: &mut usize| {
        let start = *i;
        while b.get(*i).is_some_and(u8::is_ascii_digit) {
            *i += 1;
        }
        *i > start
    };
    if b[*i] == b'-' {
        *i += 1;
    }
    match b.get(*i) {
        Some(b'0') => *i += 1,
        Some(b'1'..=b'9') => {
            digits(i);
        }
        _ => return false,
    }
    if b.get(*i) == Some(&b'.') {
        *i += 1;
        if !digits(i) {
            return false;
        }
    }
    if matches!(b.get(*i), Some(b'e' | b'E')) {
        *i += 1;
        if matches!(b.get(*i), Some(b'+' | b'-')) {
            *i += 1;
        }
        if !digits(i) {
            return false;
        }
    }
    true
}

/// The instant of an RFC 3339 time as Go's `time.Parse` with `RFC3339Nano`
/// reads it, in seconds since the epoch and nanoseconds. Go reads more than
/// the standard form: a comma may start the fraction, an hour may have one
/// digit, and an offset may be as much as 24:00 or have 60 minutes.
fn parse_time(s: &str) -> Option<(i64, i64)> {
    let b = s.as_bytes();
    let num = |at: usize, len: usize| -> Option<i64> {
        let d = b.get(at..at + len)?;
        d.iter()
            .all(u8::is_ascii_digit)
            .then(|| d.iter().fold(0i64, |n, &c| n * 10 + i64::from(c - b'0')))
    };
    let year = num(0, 4)?;
    if b.get(4) != Some(&b'-') {
        return None;
    }
    let month = num(5, 2)?;
    if !(1..=12).contains(&month) || b.get(7) != Some(&b'-') {
        return None;
    }
    let day = num(8, 2)?;
    if day < 1 || day > days_in(month, year) || b.get(10) != Some(&b'T') {
        return None;
    }
    // An hour may have one digit, which the colon after it then ends.
    let (hour, colon) = match num(11, 2) {
        Some(h) => (h, 13),
        None => (num(11, 1)?, 12),
    };
    if hour > 23 || b.get(colon) != Some(&b':') {
        return None;
    }
    let at = colon + 1;
    let minute = num(at, 2)?;
    if minute > 59 || b.get(at + 2) != Some(&b':') {
        return None;
    }
    let second = num(at + 3, 2)?;
    if second > 59 {
        return None;
    }
    let mut rest = at + 5;
    let mut nsec = 0i64;
    if matches!(b.get(rest), Some(b'.' | b',')) && b.get(rest + 1).is_some_and(u8::is_ascii_digit) {
        let digits = b[rest + 1..]
            .iter()
            .take_while(|c| c.is_ascii_digit())
            .count();
        let kept = digits.min(9);
        nsec = b[rest + 1..rest + 1 + kept]
            .iter()
            .fold(0i64, |n, &c| n * 10 + i64::from(c - b'0'));
        for _ in kept..9 {
            nsec *= 10;
        }
        rest += 1 + digits;
    }
    let offset = match b.get(rest..) {
        Some(b"Z") => 0,
        Some(z) if z.len() == 6 && z[3] == b':' && (z[0] == b'+' || z[0] == b'-') => {
            let (hr, mm) = (num(rest + 1, 2)?, num(rest + 4, 2)?);
            if hr > 24 || mm > 60 {
                return None;
            }
            let seconds = (hr * 60 + mm) * 60;
            if z[0] == b'-' {
                -seconds
            } else {
                seconds
            }
        }
        _ => return None,
    };
    let days = days_from_civil(year, month, day);
    Some((
        days * 86400 + hour * 3600 + minute * 60 + second - offset,
        nsec,
    ))
}

fn days_in(month: i64, year: i64) -> i64 {
    match month {
        2 if year % 4 == 0 && (year % 100 != 0 || year % 400 == 0) => 29,
        2 => 28,
        4 | 6 | 9 | 11 => 30,
        _ => 31,
    }
}

/// Days from 1970-01-01 to a date of the proleptic Gregorian calendar.
fn days_from_civil(year: i64, month: i64, day: i64) -> i64 {
    let y = if month <= 2 { year - 1 } else { year };
    let era = y.div_euclid(400);
    let yoe = y - era * 400;
    let doy = (153 * (month + if month > 2 { -3 } else { 9 }) + 2) / 5 + day - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146_097 + doe - 719_468
}
