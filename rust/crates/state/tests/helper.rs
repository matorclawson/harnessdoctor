use harnessdoctor_state::helper::{self, Image};
use harnessdoctor_state::live::Process;

fn words(line: &str) -> Vec<String> {
    line.split(' ').map(String::from).collect()
}

/// Whether process 2, a child of `parent`, is marked beside harness 1.
fn marked(cli: &str, parent: i64, path: &str, args: &str, declared: &[&str]) -> bool {
    let mut all = [Process {
        pid: 2,
        parent,
        name: String::new(),
        halted: false,
        helper: false,
    }];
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
    let declared: Vec<_> = declared.iter().map(|l| words(l)).collect();
    helper::mark(cli, 1, &mut all, &images, &declared);
    all[0].helper
}

#[test]
fn a_harnesss_own_processes() {
    let host = "/opt/codex/bin/codex-code-mode-host";
    assert!(marked("Codex", 1, host, "--listen x", &[]));
    assert!(marked(
        "Claude Code",
        1,
        "/usr/bin/caffeinate",
        "-i -t 300",
        &[]
    ));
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
        assert!(!marked(cli, parent, path, args, &[]), "{path} {args}");
    }
}

#[test]
fn declared_tool_servers() {
    let node = "/opt/homebrew/bin/node";
    let by_path = "/opt/homebrew/bin/node /srv/mail.mjs mcp";
    for line in [by_path, "node /srv/mail.mjs mcp"] {
        assert!(marked("Claude Code", 1, node, "/srv/mail.mjs mcp", &[line]));
    }
    for (args, line) in [
        ("/srv/mail.mjs watch", by_path),
        ("/srv/mail.mjs mcp extra", by_path),
        ("/srv/build.mjs", "node /srv/mail.mjs mcp"),
        ("/srv/mail.mjs mcp", "/usr/bin/node /srv/mail.mjs mcp"),
        ("/srv/mail.mjs mcp", "node"),
    ] {
        assert!(
            !marked("Claude Code", 1, node, args, &[line]),
            "{args} {line}"
        );
    }
    assert!(!marked(
        "Claude Code",
        9,
        node,
        "/srv/mail.mjs mcp",
        &[by_path]
    ));
}
