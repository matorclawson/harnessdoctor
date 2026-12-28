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
/// nearest bound, anything else that is no number gives zero. Go takes the
/// digits in turn into 64 bits without a sign and stops when those are full, so
/// what follows that many digits is not looked at.
pub fn atoi(s: &[u8]) -> (i64, bool) {
    let (negative, digits) = match s.first() {
        Some(b'-') => (true, &s[1..]),
        Some(b'+') => (false, &s[1..]),
        _ => (false, s),
    };
    let bound = if negative { i64::MIN } else { i64::MAX };
    if digits.is_empty() {
        return (0, false);
    }
    let mut n: u64 = 0;
    for &b in digits {
        if !b.is_ascii_digit() {
            return (0, false);
        }
        let digit = u64::from(b - b'0');
        match n.checked_mul(10).and_then(|n| n.checked_add(digit)) {
            Some(next) => n = next,
            None => return (bound, false),
        }
    }
    let number = if negative {
        0i64.checked_sub_unsigned(n)
    } else {
        i64::try_from(n).ok()
    };
    number.map_or((bound, false), |n| (n, true))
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
