//! Whether a session is at work, asking, stopped or idle, and why it is idle.
//!
//! Idle is never read off a prompt alone: a modal, a status line of work under
//! way, a background job or a build among the pane's processes each outrank it,
//! and where the processes could not be read the answer is unknown.

pub mod detail;
pub mod helper;
pub mod live;
pub mod reason;
