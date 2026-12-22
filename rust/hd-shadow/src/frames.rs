//! The frames of the Go collector's outbox journal (`journal.v1` of Dostoevsky
//! 0.3): a 20-byte header (signature, payload length, CRC-32C of the payload,
//! CRC-32C of the first 16 header bytes, all big endian) and a JSON payload.
//! This reads them and never writes.

pub const HEADER: usize = 20;
pub const MAX_FRAME: usize = 4 << 20;
const SIG_V2: &[u8; 8] = b"DOST0002";
const SIG_V1: &[u8; 8] = b"DOST0001";

/// CRC-32C (Castagnoli), as Go's `crc32.MakeTable(crc32.Castagnoli)`.
pub fn crc32c(data: &[u8]) -> u32 {
    static TABLE: std::sync::OnceLock<[u32; 256]> = std::sync::OnceLock::new();
    let t = TABLE.get_or_init(|| {
        let mut t = [0u32; 256];
        for (i, e) in t.iter_mut().enumerate() {
            let mut c = i as u32;
            for _ in 0..8 {
                c = if c & 1 == 1 { (c >> 1) ^ 0x82F6_3B78 } else { c >> 1 };
            }
            *e = c;
        }
        t
    });
    !data
        .iter()
        .fold(!0u32, |c, b| t[((c ^ u32::from(*b)) & 0xff) as usize] ^ (c >> 8))
}

/// One frame, as written.
pub fn encode(payload: &[u8]) -> Vec<u8> {
    let mut f = Vec::with_capacity(HEADER + payload.len());
    f.extend_from_slice(SIG_V2);
    f.extend_from_slice(&(payload.len() as u32).to_be_bytes());
    f.extend_from_slice(&crc32c(payload).to_be_bytes());
    let h = crc32c(&f[..16]);
    f.extend_from_slice(&h.to_be_bytes());
    f.extend_from_slice(payload);
    f
}

/// What stopped the reading of a run of frames.
#[derive(Debug, PartialEq, Eq)]
pub enum Stop {
    /// The bytes end at a frame boundary.
    Clean,
    /// A frame is cut short: the writer has not finished it, or has not synced it.
    Partial,
    /// A header or a payload is wrong: the position is where it begins.
    Bad(&'static str),
}

/// The complete, valid frames at the start of `bytes` as payload ranges, how many
/// bytes they take, and why reading stopped.
pub fn parse(bytes: &[u8]) -> (Vec<std::ops::Range<usize>>, usize, Stop) {
    let (mut out, mut at) = (Vec::new(), 0usize);
    loop {
        if at == bytes.len() {
            return (out, at, Stop::Clean);
        }
        if bytes.len() - at < HEADER {
            return (out, at, Stop::Partial);
        }
        let h = &bytes[at..at + HEADER];
        let sig_ok = &h[..8] == SIG_V2 || &h[..8] == SIG_V1;
        if !sig_ok || u32::from_be_bytes(h[16..20].try_into().unwrap()) != crc32c(&h[..16]) {
            return (out, at, Stop::Bad("invalid header"));
        }
        let size = u32::from_be_bytes(h[8..12].try_into().unwrap()) as usize;
        if size == 0 || size > MAX_FRAME {
            return (out, at, Stop::Bad("invalid length"));
        }
        let end = at + HEADER + size;
        if end > bytes.len() {
            return (out, at, Stop::Partial);
        }
        let payload = at + HEADER..end;
        if crc32c(&bytes[payload.clone()]) != u32::from_be_bytes(h[12..16].try_into().unwrap()) {
            return (out, at, Stop::Bad("checksum mismatch"));
        }
        out.push(payload);
        at = end;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn crc32c_matches_the_published_check_value() {
        assert_eq!(crc32c(b"123456789"), 0xE306_9283);
        assert_eq!(crc32c(b""), 0);
    }

    #[test]
    fn frames_round_trip_and_a_cut_tail_waits() {
        let mut b = encode(b"{\"a\":1}");
        b.extend(encode(b"{\"b\":2}"));
        let (f, used, stop) = parse(&b);
        assert_eq!((f.len(), used, stop), (2, b.len(), Stop::Clean));
        assert_eq!(&b[f[1].clone()], b"{\"b\":2}");
        for cut in 1..b.len() - (HEADER + 7) {
            let (f, used, stop) = parse(&b[..HEADER + 7 + cut]);
            assert_eq!(f.len(), 1);
            assert_eq!(used, HEADER + 7);
            assert_eq!(stop, Stop::Partial, "cut {cut}");
        }
    }

    #[test]
    fn a_damaged_frame_stops_the_reading_where_it_begins() {
        let mut b = encode(b"one");
        let second = b.len();
        b.extend(encode(b"two"));
        let n = b.len();
        b[n - 1] ^= 1;
        assert_eq!(parse(&b), (vec![HEADER..HEADER + 3], second, Stop::Bad("checksum mismatch")));
        let mut c = encode(b"one");
        c[3] ^= 1;
        assert_eq!(parse(&c).2, Stop::Bad("invalid header"));
    }

    #[test]
    fn the_older_signature_is_read_too() {
        let mut f = encode(b"x");
        f[..8].copy_from_slice(SIG_V1);
        let h = crc32c(&f[..16]);
        f[16..20].copy_from_slice(&h.to_be_bytes());
        assert_eq!(parse(&f).0.len(), 1);
    }
}
