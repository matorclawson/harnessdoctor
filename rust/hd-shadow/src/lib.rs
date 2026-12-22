//! hd-shadow: a read-only shadow tap on the Go collector's outbox journal. It
//! tails `journal.v1`, mirrors every complete frame into a Dostoevsky v42.28
//! stream in batches of 64 under its own state directory, and reports what it
//! did. It opens the journal read-only and takes no lock on it, it has no
//! network code, and it writes only below the state directory: the Go collector
//! stays authoritative and cannot be slowed by it, beyond the page cache.

pub mod frames;
pub mod sha256;
pub mod shadow;
