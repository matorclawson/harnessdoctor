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
    let started = (
        started_ms.div_euclid(1_000),
        started_ms.rem_euclid(1_000) * 1_000_000,
    );
    recorded_pid == pid
        && session.len() == 36
        && session
            .bytes()
            .all(|byte| byte.is_ascii_hexdigit() || byte == b'-')
        && started >= began
}
