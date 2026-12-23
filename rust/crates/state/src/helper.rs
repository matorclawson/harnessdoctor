//! Which processes under a harness are its own and no task.
//!
//! A process is a helper only by what it runs, never by its name or age alone,
//! and only as the harness's own child: what the harness's shell starts is a
//! task whatever it runs. What a helper starts is not marked.
//!
//! What can work inside its own process is never one, however it was set up: a
//! tool server, or Codex's code-mode host, can be on a long call with nothing on
//! the screen to say so.

use crate::live::Process;

/// What one process runs, read in the same snapshot as the process table.
#[derive(Clone, Debug, Default)]
pub struct Image {
    pub pid: i64,
    /// The executable's path with every link resolved.
    pub path: String,
    /// The arguments after the program's own name.
    pub args: Vec<String>,
}

/// Marks the harness's helpers and unmarks every other process, so that no mark
/// outlives what it was given for. `cli` is the census's name for the harness.
pub fn mark(cli: &str, harness: i64, processes: &mut [Process], images: &[Image]) {
    for p in processes.iter_mut() {
        // Claude Code holds the machine awake. With no program to run, that
        // does no work.
        p.helper = cli == "Claude Code"
            && p.parent == harness
            && images
                .iter()
                .any(|i| i.pid == p.pid && i.path == "/usr/bin/caffeinate" && holds_only(&i.args));
    }
}

/// `-i -t 300`: the flags Claude Code gives, and no utility after them.
fn holds_only(args: &[String]) -> bool {
    matches!(args, [i, t, seconds]
        if i == "-i" && t == "-t"
            && !seconds.is_empty() && seconds.bytes().all(|b| b.is_ascii_digit()))
}
