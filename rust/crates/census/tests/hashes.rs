//! The hashes a row carries, against what Go's `crypto/sha256` gives.

use harnessdoctor_census::follow::followed_id;
use harnessdoctor_census::screen::hash;

#[test]
fn a_screen_is_known_by_the_start_of_its_hash() {
    assert_eq!(hash(b"abc"), "ba7816bf8f01cfea414140de");
    // The bytes as captured, whether or not they are text.
    assert_eq!(hash(b"a screen\n\xff"), "f89a437348e557797d04d7e9");
}

// The lengths at which the padding takes another block, and several blocks.
#[test]
fn a_screen_of_any_length_hashes_as_in_go() {
    for (length, expected) in [
        (0, "e3b0c44298fc1c149afbf4c8"),
        (55, "463eb28e72f82e0a96c0a4cc"),
        (56, "da2ae4d6b36748f2a318f23e"),
        (63, "29af2686fd53374a36b08466"),
        (64, "fdeab9acf3710362bd2658cd"),
        (65, "4bfd2c8b6f1eec7a2afeb48b"),
        (1000, "4e4c294b331f7a2099a379be"),
    ] {
        let screen: Vec<u8> = (0..=250).cycle().take(length).collect();
        assert_eq!(hash(&screen), expected, "{length} bytes");
    }
}

#[test]
fn an_added_row_is_named_for_its_pane_machine_and_server() {
    let id = followed_id("laptop", "/tmp/tmux-501/default,123", "%7");
    assert_eq!(id, "pane-7-897b24e75675e829ae89");
    assert_ne!(followed_id("desk", "/tmp/tmux-501/default,123", "%7"), id);
    assert_ne!(followed_id("laptop", "/tmp/tmux-501/default,124", "%7"), id);
}
