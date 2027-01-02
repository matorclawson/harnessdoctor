//! Shared RustCrypto SHA-256 for evidence digests.
use sha2::{Digest, Sha256};
pub fn hex(data: &[u8]) -> String {
    format!("{:x}", Sha256::digest(data))
}
/// The digests of `head` and of `head` followed by `rest`, hashing `head` once.
pub fn hex_and_with(head: &[u8], rest: &[u8]) -> (String, String) {
    let mut hash = Sha256::new();
    hash.update(head);
    let first = format!("{:x}", hash.clone().finalize());
    hash.update(rest);
    (first, format!("{:x}", hash.finalize()))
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
        let both = super::hex_and_with(b"ab", b"c");
        assert_eq!(both, (super::hex(b"ab"), super::hex(b"abc")));
    }
}
