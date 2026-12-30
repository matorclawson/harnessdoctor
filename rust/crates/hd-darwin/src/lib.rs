//! Small native boundary for the macOS collector. No borrowed pointers leave this crate.
#![deny(unsafe_op_in_unsafe_fn)]
#[cfg(any(target_os = "macos", test))]
fn argv(data: &[u8]) -> Option<Vec<Vec<u8>>> {
    let count = i32::from_ne_bytes(data.get(..4)?.try_into().ok()?);
    if !(1..=4096).contains(&count) {
        return None;
    }
    let mut raw = data.get(4..)?;
    raw = raw.get(raw.iter().position(|&b| b == 0)?..)?;
    raw = raw.get(raw.iter().position(|&b| b != 0)?..)?;
    let mut args = Vec::new();
    for _ in 0..count {
        let end = raw.iter().position(|&b| b == 0)?;
        args.push(raw[..end].to_vec());
        raw = &raw[end + 1..];
    }
    Some(args)
}
#[cfg(test)]
#[test]
fn excludes_environment() {
    let mut bytes = 2i32.to_ne_bytes().to_vec();
    bytes.extend(b"/bin/sh\0\0sh\0-c\0SECRET=example\0");
    assert_eq!(argv(&bytes).unwrap(), vec![b"sh", b"-c"]);
    assert!(argv(&bytes[..14]).is_none());
}
#[cfg(target_os = "macos")]
mod native;
#[cfg(target_os = "macos")]
pub use native::*;
