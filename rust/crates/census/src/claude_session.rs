//! Attribution of a decoded Claude session record to an observed process start.

/// Checks the process number, the Go session ID format, and the start time.
///
/// A process start is a (Unix second, nanosecond) pair from the process listing.
/// The record uses Unix milliseconds. A record at the same instant is accepted.
pub fn matches(
    pid: i64,
    recorded_pid: i64,
    session: &str,
    started_ms: i64,
    began: (i64, i64),
) -> bool {
    // Compare instants rather than raw pairs, matching Go's normalization of
    // nanoseconds outside the usual one-second range.
    let started = i128::from(started_ms) * 1_000_000;
    let began = i128::from(began.0) * 1_000_000_000 + i128::from(began.1);
    recorded_pid == pid
        && session.len() == 36
        && session
            .bytes()
            .all(|byte| byte.is_ascii_hexdigit() || byte == b'-')
        && started >= began
}
