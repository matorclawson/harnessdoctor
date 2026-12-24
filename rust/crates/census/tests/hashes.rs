//! The hashes a row carries, against what Go's `crypto/sha256` gives.

use harnessdoctor_census::follow::followed_id;
use harnessdoctor_census::screen::hash;

#[test]
fn a_screen_is_known_by_the_start_of_its_hash() {
    assert_eq!(hash(b"abc"), "ba7816bf8f01cfea414140de");
    // The bytes as captured, whether or not they are text.
    assert_eq!(hash(b"a screen\n\xff"), "f89a437348e557797d04d7e9");
}

#[test]
fn an_added_row_is_named_for_its_pane_machine_and_server() {
    let id = followed_id("laptop", "/tmp/tmux-501/default,123", "%7");
    assert_eq!(id, "pane-7-897b24e75675e829ae89");
    assert_ne!(followed_id("desk", "/tmp/tmux-501/default,123", "%7"), id);
    assert_ne!(followed_id("laptop", "/tmp/tmux-501/default,124", "%7"), id);
}
