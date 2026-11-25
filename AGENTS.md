# Harnessdoctor for agents

In split deployments, the owner pairs the host once. Run registration on the collector host and read the dashboard on the authenticated server. The signed transport handles retries and acknowledgments. See [split deployment](DEPLOYMENT.md).

Use the local CLI to register a Codex or Claude Code session. A human or host supervisor owns the live monitor process. Keep the monitor and registering client under an account that can see the same tmux server. The installed command is harnessdoctor. For a portable release, use the absolute path to its run launcher for all commands.

1. Run `harnessdoctor discover`. Parse the JSON schema version, supported harnesses and actions. This command also works offline.
2. Run `harnessdoctor status`. If the daemon is unreachable, report it or start it if you own that host task. If demo is true, select the live monitor before verifying registration. Use `--url http://HOST:PORT` on status for a nondefault listener.
3. In the target tmux pane, run `harnessdoctor register --harness codex` or `harnessdoctor register --harness claude-code`. For an explicit target, pass `--pane %N`. Choose a stable name with `--id api-refactor` if the session must keep its URL across pane replacements. The registration command targets the local inventory. Pass the daemon's `--config FILE` if it uses a custom one.
4. Read id, state, page and api from stdout. Both registered and already_registered are successful. Registration can precede the monitor. A confirmation of an inventory write does not establish a live observation.
5. Run `harnessdoctor status --id ID` until it returns the session. Allow a few seconds for reload and the first probe. An unknown state is valid when an input such as mail is unavailable. Commands return structured errors on stderr and a nonzero exit code on failure.
6. For continuous observation, GET /api/sessions and pass its cursor to /api/watch?cursor=N. Keep the returned cursor. Use /api/repositories for linked branches, worktrees and pull requests. The CLI never types into the harness.

A registration collision reports an error and preserves the inventory. For an intentional pane replacement, update the existing inventory entry. The live monitor validates and reloads it. The built-in HTTP API is read-only and assumes a trusted caller.
