//! The calendar as Go's `time` package works it out, for the readers of times.

pub(crate) fn days_in(month: i64, year: i64) -> i64 {
    match month {
        2 if year % 4 == 0 && (year % 100 != 0 || year % 400 == 0) => 29,
        2 => 28,
        4 | 6 | 9 | 11 => 30,
        _ => 31,
    }
}

/// Days from 1970-01-01 to a date of the proleptic Gregorian calendar.
pub(crate) fn days_from_civil(year: i64, month: i64, day: i64) -> i64 {
    let y = if month <= 2 { year - 1 } else { year };
    let era = y.div_euclid(400);
    let yoe = y - era * 400;
    let doy = (153 * (month + if month > 2 { -3 } else { 9 }) + 2) / 5 + day - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146_097 + doe - 719_468
}

/// The nanoseconds of a fraction of a second: its digits, of which Go keeps nine.
pub(crate) fn nanoseconds(digits: &[u8]) -> i64 {
    let kept = digits.len().min(9);
    let n = digits[..kept]
        .iter()
        .fold(0i64, |n, &c| n * 10 + i64::from(c - b'0'));
    n * 10i64.pow((9 - kept) as u32)
}
