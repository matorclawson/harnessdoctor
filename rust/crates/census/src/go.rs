//! The few Go standard library behaviours the census's bytes depend on. Input
//! need not be UTF-8: bytes that are not are never space.

/// Splits into characters, marking those Go's `unicode.IsSpace` accepts.
fn spaces(s: &[u8]) -> impl Iterator<Item = (usize, usize, bool)> + '_ {
    let mut at = 0;
    s.utf8_chunks().flat_map(move |chunk| {
        let mut found = Vec::new();
        for c in chunk.valid().chars() {
            found.push((at, c.len_utf8(), c.is_whitespace()));
            at += c.len_utf8();
        }
        for _ in chunk.invalid() {
            found.push((at, 1, false));
            at += 1;
        }
        found
    })
}

/// `strings.Fields`.
pub fn fields(s: &[u8]) -> Vec<Vec<u8>> {
    let mut out = Vec::new();
    let mut word = Vec::new();
    for (at, len, space) in spaces(s) {
        if !space {
            word.extend_from_slice(&s[at..at + len]);
        } else if !word.is_empty() {
            out.push(std::mem::take(&mut word));
        }
    }
    if !word.is_empty() {
        out.push(word);
    }
    out
}

/// `strings.TrimSpace`.
pub fn trim_space(s: &[u8]) -> &[u8] {
    let mut kept: Option<(usize, usize)> = None;
    for (at, len, space) in spaces(s) {
        if !space {
            kept = Some((kept.map_or(at, |k| k.0), at + len));
        }
    }
    kept.map_or(&[], |(from, to)| &s[from..to])
}

/// `strings.Cut` at the first space.
pub fn cut_space(s: &[u8]) -> (&[u8], &[u8]) {
    match s.iter().position(|&b| b == b' ') {
        Some(i) => (&s[..i], &s[i + 1..]),
        None => (s, &[]),
    }
}

/// `strconv.Atoi`: the number, and whether it was read. Out of range gives the
/// nearest bound, anything else that is no number gives zero.
pub fn atoi(s: &[u8]) -> (i64, bool) {
    let digits = match s.first() {
        Some(b'+' | b'-') => &s[1..],
        _ => s,
    };
    if digits.is_empty() || !digits.iter().all(u8::is_ascii_digit) {
        return (0, false);
    }
    match std::str::from_utf8(s).ok().and_then(|t| t.parse().ok()) {
        Some(n) => (n, true),
        None if s[0] == b'-' => (i64::MIN, false),
        None => (i64::MAX, false),
    }
}

/// `filepath.Base` on a slash-separated system.
pub fn base(path: &[u8]) -> &[u8] {
    if path.is_empty() {
        return b".";
    }
    match path.iter().rposition(|&b| b != b'/') {
        None => b"/",
        Some(end) => {
            let path = &path[..=end];
            let start = path.iter().rposition(|&b| b == b'/').map_or(0, |i| i + 1);
            &path[start..]
        }
    }
}
