use harnessdoctor_state::helper::{self, Image};
use harnessdoctor_state::live::Process;

fn words(line: &str) -> Vec<String> {
    line.split(' ').map(String::from).collect()
}

/// Whether process 2, a child of `parent`, is marked beside harness 1.
fn marked(cli: &str, parent: i64, path: &str, args: &str) -> bool {
    let mut all = [Process {
        pid: 2,
        parent,
        name: String::new(),
        halted: false,
        helper: false,
    }];
    mark(cli, &mut all, path, args);
    all[0].helper
}

fn mark(cli: &str, all: &mut [Process], path: &str, args: &str) {
    let images = [
        Image {
            pid: 1,
            path: "/opt/codex/bin/codex".into(),
            args: Vec::new(),
        },
        Image {
            pid: 2,
            path: path.into(),
            args: words(args),
        },
    ];
    helper::mark(cli, 1, all, &images);
}

#[test]
fn a_harnesss_own_processes() {
    let host = "/opt/codex/bin/codex-code-mode-host";
    assert!(marked("Codex", 1, host, "--listen x"));
    assert!(marked("Claude Code", 1, "/usr/bin/caffeinate", "-i -t 300"));
    for (cli, parent, path, args) in [
        // Started by a shell of the harness, or for another harness.
        ("Codex", 9, host, "--listen x"),
        ("Claude Code", 1, host, "--listen x"),
        // The name alone, from somewhere else.
        ("Codex", 1, "/tmp/codex-code-mode-host", "--listen x"),
        ("Codex", 1, "/opt/codex/bin/x/codex-code-mode-host", ""),
        ("Claude Code", 1, "/tmp/caffeinate", "-i -t 300"),
        // caffeinate running a program waits for it.
        ("Claude Code", 1, "/usr/bin/caffeinate", "-i make"),
        ("Claude Code", 1, "/usr/bin/caffeinate", "-i -t 300 make"),
    ] {
        assert!(!marked(cli, parent, path, args), "{path} {args}");
    }
}

#[test]
fn a_tool_server_is_no_helper() {
    let node = "/opt/homebrew/bin/node";
    for cli in ["Claude Code", "Codex"] {
        assert!(!marked(cli, 1, node, "/srv/mail.mjs mcp"));
    }
}

#[test]
fn a_mark_does_not_outlive_its_image() {
    // The same entry after an exec, or a process given the same number.
    let mut all = [Process {
        pid: 2,
        parent: 1,
        name: String::new(),
        halted: false,
        helper: false,
    }];
    mark("Claude Code", &mut all, "/usr/bin/caffeinate", "-i -t 300");
    assert!(all[0].helper);
    mark("Claude Code", &mut all, "/bin/sleep", "300");
    assert!(!all[0].helper);
}
