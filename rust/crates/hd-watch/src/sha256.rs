//! Shared RustCrypto SHA-256 for evidence digests.
use sha2::{Digest, Sha256};
pub fn hex(data: &[u8]) -> String {
    format!("{:x}", Sha256::digest(data))
}
#[cfg(test)]
mod tests {
    #[test]
    fn known_vectors() {
        assert_eq!(
            super::hex(b""),
            "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
        );
        assert_eq!(
            super::hex(b"abc"),
            "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
        );
        let long = vec![b'a'; 1000];
        assert_eq!(super::hex(&long).len(), 64);
    }
}
