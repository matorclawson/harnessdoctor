//! hd-watch observes coding-agent seats and says, line by line, what each is
//! doing, and whether what it claims is true. It only reads: it never types into
//! a seat, never changes one, and depends on no other product, so it can be
//! folded into another program without a rewrite.
//!
//! Three tiers, cheapest first: [`tier1`] reflexes on the screen text, [`tier2`]
//! text statistics and the host's own ground truth, and [`prompt`] and
//! [`ollama`] for a local model, asked only about the few turns the other two
//! cannot settle.

pub mod gate;
pub mod jev;
pub mod json;
pub mod ollama;
pub mod prompt;
pub mod sha256;
pub mod slow;
pub mod source;
pub mod state;
pub mod tier1;
pub mod tier2;
pub mod watch;
