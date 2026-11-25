# Harnessdoctor

Monitor sessions running in tmux. A session is one running instance you want to monitor. A harness is whatever runs it: a coding tool, your own program or a plain shell. Open Session overview to see activity and inspect sessions that need attention.

Open source under MIT · Dreamhuggers Pte. Ltd., Singapore · [Source repository](https://github.com/rodriveracom/harnessdoctor)

## Run on two hosts

The collector runs on the machine hosting your sessions and the dashboard on a server. You need a terminal and a browser, and type every step yourself. To set up the server and claim it, follow [Start the server](DEPLOYMENT.md).

**Which credential goes where.** The collector credential only sends observations and belongs in the account that runs your sessions. Agents in that account can forge or suppress telemetry for every session attributed to the host. The sign-in CLI (`harnessdoctor login`) grants owner access and belongs in an account of your own that no agent or other person uses. See [which credential is safe where](DEPLOYMENT.md#which-credential-is-safe-where).

Sign in to your server and open **Devices**. The page guides each step and shows one command at a time:

1. **First choose, then install.** For your own sign-in CLI, use no command from the server: take a release file whose SHA256 you verify.

   For a collector machine:

   **Run as:** your sessions' account (e.g. `rodbot`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

   ```sh
   curl -fsSL https://SERVER/install.sh | sh -s -- https://SERVER
   ```

   For your own sign-in CLI:

   **Run as:** your own account, outside tmux · **Where:** your own computer · **sudo:** no, do not use sudo

   ```sh
   ./FILE install --collector
   ```
2. Choose what you are adding and **run the command shown**.
3. **Paste the terminal's code** on the page, then the page's code into the terminal.
4. A collector command then registers your running tmux sessions and starts the collector in the background. Add a later session in its pane, replacing `none` with `codex`, `claude-code` or your own:

   **Run as:** your sessions' account, in the session's tmux pane · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

   ```sh
   harnessdoctor register --harness none
   ```

To upgrade a collector later:

**Run as:** your sessions' account (e.g. `rodbot`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
harnessdoctor upgrade
```

 Update your sign-in CLI only from a release whose SHA256 you verify yourself.

## Start here

**Try the release.** Extract the runnable ZIP and start the demo:

**Run as:** your own account · **Where:** the machine you build or try it on · **sudo:** no, do not use sudo

```sh
./run -demo
```

 Open **http://127.0.0.1:8812/start** for the guide, or **/sessions** for the 24-session walkthrough. The runnable ZIP needs no Go or Node installation.

**Monitor your own work.** From the release directory:

**Run as:** your sessions' account (e.g. `rodbot`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
./install
```

Then use the absolute launcher path printed by the installer, or `harnessdoctor` if your user bin directory is on PATH. Start it without flags for a live monitor. Open **/start**. From the session's tmux pane, run:

**Run as:** your sessions' account, in the session's tmux pane · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
harnessdoctor register --harness none
```

Replace `none` with `codex`, `claude-code` or the name of whatever runs the session. Usage tracking reads Codex and Claude Code logs; other sessions are observed through their pane and processes.

Use one command per session. The result contains a session ID and permalink. The running monitor reloads the inventory automatically. Outside the target pane, list the panes with the command below and supply `--pane %N`. Registration also works before starting the daemon. To use the release without installing, use the absolute path to its `run` launcher consistently for the monitor and client. Installed and portable setups have separate inventories.

**Run as:** your sessions' account (e.g. `rodbot`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
tmux list-panes -a -F '#{pane_id} #{session_name}'
```

**For scripts and agents (optional).** The first command below gives offline JSON capabilities (or GET **/api/discovery** on a running instance); the second, after registering, the first observed facts. [Agent onboarding](AGENTS.md) includes retries, error handling, custom endpoints and the watch cursor workflow.

**Run as:** your sessions' account (e.g. `rodbot`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
harnessdoctor discover
harnessdoctor status --id ID
```

**From a public source checkout.** Install Go 1.22+, Node 24 and npm, then start from the checkout. The target builds the UI and local Go binary, then starts the live monitor. Register from another terminal. Source builds use portable paths by default.

**Run as:** your sessions' account (e.g. `rodbot`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
make start
/absolute/path/to/checkout/run register --harness codex --pane %N
```

**Installation paths.** The installer uses `~/.local/bin/harnessdoctor` and versioned application files under `~/.local/share/harnessdoctor/releases`. Installed configuration lives in `~/.config/harnessdoctor/sessions.json` and journal data in `~/.local/state/harnessdoctor`. XDG_DATA_HOME, XDG_CONFIG_HOME, XDG_STATE_HOME and HARNESSDOCTOR_BIN_DIR can override these locations. Reinstalling preserves user data. A portable start creates `config/sessions.json` on first use. Explicit inventory files must exist.

See [CHANGELOG.md](CHANGELOG.md) for the complete release history and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for included components.

## Limits

- Registration needs a tmux pane. A plain shell works inside tmux.
- Token usage is read from Codex and Claude Code logs. A session without a readable token log can show as unknown.

## Run the demo

From the extracted project directory start the demo, then open **http://127.0.0.1:8812**. The archive includes the static UI and binaries for Apple silicon, Linux ARM64 and Linux AMD64. The 24-session walkthrough contains 12 working sessions, six idle sessions and six attention cases. Demo data lives under `data/demo`. The demo is a historical snapshot. Live collection uses `data/live`.

**Run as:** your own account · **Where:** the machine running the monitor · **sudo:** no, do not use sudo

```sh
./run -demo
```

## Page URLs

Go serves a fresh HTML document for each navigation. The initial HTML includes the requested resource, links and a page-specific title. React enhances that document with live observations, charts and controls. The packaged daemon serves all pages and assets directly.

| View | Canonical path |
|---|---|
| Session overview | `/sessions` |
| Session details | `/sessions/{session-id}` |
| Attention queue | `/attention` |
| Repository directory | `/repositories` |
| GitHub repository | `/repositories/{owner}/{repo}` |
| Local-only repository | `/repositories/{local-id}` |
| Worktree | Append `/worktrees/{worktree-id}` to its repository URL |
| Settings | `/settings` |
| Onboarding | `/start` |

Search, status, harness and sort travel in query parameters, for example `/sessions?status=working&harness=claude-code&sort=context` or `/attention?q=approval`. Sort values are priority, age, context and name. The home URL redirects to /sessions. Earlier fragment bookmarks migrate in browsers with JavaScript enabled. An unknown or currently unobserved resource returns HTTP 404. Worktree identifiers are derived from the checkout path and stay stable across branch changes at that path. Share a URL on the monitor host reachable by the recipient. Client appearance is a device preference.

## Connect your development machine

1. For advanced configuration, use `config/example.json` as a reference for the active inventory. Add one entry per session, using a stable ID, host label, harness name and an exact tmux pane ID such as `%12`. List the pane IDs under the identity that owns the tmux server.

   **Run as:** your sessions' account (e.g. `rodbot`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

   ```sh
   tmux list-panes -a -F '#{pane_id} #{session_name}'
   ```

2. Set `log` to the current session JSONL file or a stable symlink to it. The collector tracks the inode and byte offset. Point the symlink at the next session on rollover. For Claude Code, set `window` to the deployed model window. Codex can report the window in usage records. A value of zero leaves the window unknown.
3. Optionally set `processName` to the exact executable basename seen in the pane's process tree. With this setting a surviving shell can be distinguished from a surviving harness. Omit it for wrappers with changing executable names.
4. Configure the mail bridge below, then start the monitor. The process needs access to the selected tmux server, logs and the host's ps utility. One instance observes its local host.

   **Run as:** your sessions' account (e.g. `rodbot`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

   ```sh
   ./run
   ```

5. In a second terminal, show the board. Sort choices are priority, age, context and name.

   **Run as:** your own account · **Where:** the machine running the monitor · **sudo:** no, do not use sudo

   ```sh
   ./run -board http://127.0.0.1:8812 -sort priority
   ```

The listener defaults to loopback. Remote viewing can use an SSH tunnel. The built-in API assumes a trusted local caller.

## Monitor repository work

Open **Repositories** for a workspace inventory. The session overview links each matched checkout branch. Open a session for its HEAD commit, last commit time, number of changed paths with source, test, documentation and infrastructure categories, linked open PR and other sessions sharing that worktree.

The Go collector runs an independent scan at startup and one minute after each completed scan. Each session can set an absolute `checkout` directory (a subdirectory is fine). With an empty value, the collector asks tmux for the pane’s current directory. Multiple sessions in the same checkout share one row. A GitHub origin identifies repositories across separate clones. Local-only repositories use a hash of the common Git directory. Unresolved sessions appear in their own list. A local worktree count includes registered, non-bare, non-prunable worktrees of the observed clones. File counts cover changed paths including untracked files in monitored checkouts, excluding ignored files and submodules. Git 2.31+ and support for `git worktree list --porcelain -z` are required for local collection.

For GitHub.com metrics, install the GitHub CLI and check its sign-in under the daemon's account. The CLI must have read access to each monitored repository. The collector queries origin branch refs, open/merged/lifetime PR counts, latest PR by creation time, and the latest default-branch commit. Open PR links are associated by head repository and branch. A tracked origin upstream uses its remote branch name. An unpublished local branch is checked against its local name. Fork-to-upstream PRs and enterprise hosts are outside this release. GitHub failures preserve the last successful values for a continuously observed repository, with a timestamp and status. Commit SHAs, branch names, counts and timestamps are recorded. Commit messages, file names, patches and PR bodies stay out of the journal.

**Run as:** the daemon's account · **Where:** the machine running the monitor or server · **sudo:** no, do not use sudo

```sh
gh auth status --hostname github.com
```

For worktrees on another monitored machine, configure one peer per host, for example `"peers":[{"name":"build-host","url":"http://127.0.0.1:18812"}]` for a tunnel to a second monitor. `GET /api/repositories/local` exposes local counts for discovered repositories. Peers need unique hostnames and an existing trusted connection. Remote counts cover participating hosts and their discovered clones. An unreachable, duplicate, stale or incomplete inventory shows an unknown count. Without peers the UI still shows GitHub branch counts independently.

Dostoevsky persists observation frames and the projection cursor on the repository-observations topic. The board shows the latest 96 observed changes across the workspace. Events between scans may be missed. Counts come directly from Git inventories and GitHub aggregates. The upstream latency histogram estimates median and P90 time from PR creation to merge for up to 50 recently updated merged PRs. Its duration buckets return percentile upper bounds. A 1,024-register HyperLogLog estimates distinct local checkout HEADs observed during the UTC day. Repeated observations of the same commit contribute once to the estimate. This measures checked-out revisions and carries no authorship claim. The current projection and sketch registers recover from the journal across restarts.

| Repository endpoints | Response |
|---|---|
| GET /api/repositories | Last scan, grouped worktrees, linked session IDs, GitHub facts, peer coverage, estimates and recent changes |
| GET /api/repositories/local | Local reporting hostname, scan time, completeness and repository counts |

## What is recorded

Every published observation is a typed Go struct. The record includes operational identifiers, timing, process totals, counters, a rule ID and a 96-bit truncated SHA-256 fingerprint. Screen and message text are discarded at the collector boundary. `ps` supplies command basenames for matching in memory and never requests process arguments. `config/rules.json` contains ordered first-match regular expressions. Direct terminal blockers take precedence over inferred states. Unavailable observations show as unknown. A repeated progress fingerprint is labeled **Possible loop** because a legitimate long-running command can look stationary.

Samples run at one second after working observations and two seconds otherwise, plus I/O time. Unchanged facts coalesce with a 15-second heartbeat. A single process census is shared across sessions. Usage tailing consumes complete lines, checks truncation and rotation, and checkpoints offsets with the observation. Initial attachment starts at offset zero in chunks. Large historical files can take time to catch up. Lines over 1 MiB are skipped. Codex input already includes cached input. Claude input, cache creation and cache reads are summed. Turn latency uses Codex task start/complete records or Claude user-to-next-assistant timestamps, where available. Tool-result messages can affect the Claude estimate.

## API and storage

| GET route | Result |
|---|---|
| /api/health | Daemon version and demo flag |
| /api/sessions | Priority-sorted rows and the next Dostoevsky offset |
| /api/sessions/{id} | Latest row, up to 96 transitions and 96 usage points |
| /api/watch?cursor=N | Up to 128 ordered observations from N and the next cursor. Waits up to 20 seconds |

Start with the snapshot, then long-poll using the returned cursor. Repeating a cursor replays records. The UI takes a new snapshot after a connection error. A retired observation removes a removed session. One observation partition preserves ordering across the fleet. Each state change is durable as a new observation with its transition timestamp. Recovery restores the journal, validates a local projection checkpoint against its anchor record, then replays the tail. Damaged checkpoint files fall back to replay. The journal currently retains history on disk. Monitor free space for long deployments. The release uses the supplied Dostoevsky commit 6f35c74be497ed8e5a8ac0e411f5c3472adba42f via vendoring. All product logic lives outside that dependency.

## OpenAgentInbox adapter contract

The operator's deployed endpoint contract and mailbox credentials are pending. The optional URLs target a local bridge that binds identity and mailbox on its side.

- GET to `mailURL` with query parameter `seat` returns JSON such as `{"Unread":2,"Pending":1,"Oldest":1795500000}`. Oldest is a Unix timestamp in seconds. An unavailable bridge produces unknown counts.
- POST to `alertURL` sends `id`, `seat`, `state`, `since`, `rule` and `hash`. Return 2xx after acceptance. Use the Idempotency-Key header to deduplicate retries across an acknowledgement loss or crash.
- Confirmed deliveries are tracked on the seat-alerts topic. Alerts require a current observation and a sustained attention state. The example uses 120 seconds. A single delivery worker retries while the transition is current.

## Build and verify

Use Go 1.22+ for the daemon. Build and test with the commands below. The only daemon module dependency is the vendored Dostoevsky engine. The UI uses the supplied Next.js 16, React 19, TypeScript 5.9, Tailwind 4 and Lucide versions. Node 24 is needed only to rebuild the static export with `make web`. The daemon serves the resulting directory directly. For a browser smoke test, run the demo and execute `node scripts/browser-smoke.mjs` with Playwright available. CHROME_BIN, PLAYWRIGHT_PACKAGE and DOCTOR_URL can override the test environment.

**Run as:** your own account · **Where:** your build machine · **sudo:** no, do not use sudo

```sh
make build
make test
```

Read `receipts/` for the actual build, race tests, browser checks and benchmarks, and `ACCEPTANCE.md` for outstanding fleet trials. The sketches under `upstream/` are separate proposed patches against the bundled Dostoevsky revision. The daemon consumes the unmodified engine.

The 0.1.0 API routes, inventory files and saved session links continue to work.
