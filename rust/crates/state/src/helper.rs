//! Which processes under a harness are its own and no task.
//!
//! A process is a helper only by what it runs, never by its name or age alone,
//! and only as the harness's own child: what the harness's shell starts is a
//! task whatever it runs. What a helper starts is not marked.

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

/// Marks the harness's helpers. `cli` is the census's name for the harness.
/// `declared` are whole command lines, program first, that the harness or its
/// owner is set up to run beside it: its tool servers.
pub fn mark(
    cli: &str,
    harness: i64,
    processes: &mut [Process],
    images: &[Image],
    declared: &[Vec<String>],
) {
    let image = |pid: i64| images.iter().find(|i| i.pid == pid);
    let beside = image(harness)
        .and_then(|i| i.path.rsplit_once('/'))
        .map(|p| p.0);
    for p in processes.iter_mut().filter(|p| p.parent == harness) {
        let Some(found) = image(p.pid) else {
            continue;
        };
        let own = match cli {
            // Codex's second process, installed beside it.
            "Codex" => beside
                .is_some_and(|dir| found.path.strip_prefix(dir) == Some("/codex-code-mode-host")),
            // Claude Code holds the machine awake. With no program to run,
            // that does no work.
            "Claude Code" => found.path == "/usr/bin/caffeinate" && holds_only(&found.args),
            _ => false,
        };
        p.helper |= own || declared.iter().any(|line| runs(found, line));
    }
}

/// `-i -t 300`: the flags Claude Code gives, and no utility after them.
fn holds_only(args: &[String]) -> bool {
    matches!(args, [i, t, seconds]
        if i == "-i" && t == "-t"
            && !seconds.is_empty() && seconds.bytes().all(|b| b.is_ascii_digit()))
}

/// A declared program given by path must be that file; given by name, a file of
/// that name. Every argument must be the same.
fn runs(found: &Image, line: &[String]) -> bool {
    let Some((program, args)) = line.split_first() else {
        return false;
    };
    let same = if program.contains('/') {
        found.path == *program
    } else {
        found.path.rsplit('/').next() == Some(program)
    };
    // A bare program names too much: "node" would take every script.
    same && !args.is_empty() && found.args == args
}
