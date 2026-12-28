# Using Harnessdoctor

Setup and operating detail. Start with the [README](../README.md); to run a server, follow [DEPLOYMENT.md](../DEPLOYMENT.md).

## Keep the session list current

Registration is a fixed list. To have the collector follow its tmux server instead, upgrade the server first, then add `"follow": true` to the top level of the collector's `sessions.json` (beside `sessions`). Every few seconds it then:

- adds each tmux session that has no row, by the pane it currently shows. This reports the state **and the tmux name** of every session on that server, so leave it off if some should stay private. A name made of allowed characters is sent whatever it says: keep secrets, customer names and other private text out of session names on a followed server. A row it adds is marked `"followed": true` and gets an ID built from this collector, the tmux server and the pane, so no other pane ever has it.
- shows a session under its current tmux name. A row stays with its pane, so its address and history do not change. A name with spaces or other characters outside letters, digits, dots, hyphens and underscores is not shown.
- retires a row it added once the pane has exited, including a dead pane tmux retains. A row you registered by hand stays, with its `log`, other settings and history: it moves to the pane its session shows next. While its session is closed it is not on the board, unless the host recorded that it closed it on purpose: then it stays as **Offline** (see below). Delete it from the inventory if the session is gone for good, and remove every line for it from the host's record of closed sessions too, or it is listed as **Offline** from the record.

If tmux cannot be listed, nothing changes. After the tmux server restarts, rows you registered by hand keep their IDs and are matched to sessions by name; one whose session is not back yet waits under `parked` in the inventory, settings and all, and returns with it. Delete it there if the session is gone for good. While a row waits it is off the board, and what the board showed of its history goes with it: it returns under the same ID with a new history. Switching `follow` off does not bring a waiting row back: move its entry from `parked` to `sessions` yourself and give it the current pane ID. Rows that following added are replaced.

Set `"follow": false`, or remove it, to stop. From its next check the collector stops reporting every row marked `followed`, even one you later registered again, and stops sending names, whether or not it can rewrite the file. It keeps reporting the other rows. Observations already queued are still delivered. The server drops a retired session from its board; records already in its journal, names included, stay until retention removes them.

### What a row shows

A row for Codex or Claude Code shows the harness that runs in its pane, so a session restarted in the other one changes with it; with nothing running it keeps the last one seen. A `log`, `processName` or `window` set by hand applies only to the harness the row was written for. A row leaves the board when its tmux session is closed: the tmux server it was recorded on answers and has no session of that name, and no mail listener or background run of that name is waiting. The row stays in the inventory and returns with its session. A tmux server that restarted, or cannot be read, removes nothing.

### Find sessions without registering them

Add `"discover": true` to the top level of `sessions.json` (it has no effect while `follow` is on). At every check the collector then adds a row for each tmux session in which Codex or Claude Code runs and that no row covers, named after the session, so the row keeps its history when the session restarts or moves to a new pane. It stays, as stopped, when the session goes. A seat that has only its OpenAgentInbox mail listener on this machine is listed as long as the listener runs. Only processes of the account whose tmux server is read name a seat. This sends those session and seat names, so it is off unless you switch it on; switching it off stops every row it added from being reported, and discards repository reports still being gathered from them; observations already queued are delivered, and the server retires the rows. Added rows are kept under `discovered` in the inventory, apart from `sessions`, so an earlier release never reports them. A registered row whose recorded pane number a newly found session has taken is given a number no pane reaches; it keeps its ID, history and session.

   **Run as:** your sessions' account, in the session's tmux pane · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

   ```sh
   harnessdoctor register --harness none
   ```

To upgrade a collector later:

**Run as:** your sessions' account (e.g. `dev`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
harnessdoctor upgrade
```

 Update your sign-in CLI only from a release whose SHA256 you verify yourself.

### Show context use without configuring logs

Add `"findLogs": true` to the top level of `sessions.json`. A row without a `log` then takes the transcript of the harness running in its pane: Claude Code records each process's session under `~/.claude` (further directories matching `~/.claude-*` and `~/.claude-*/*` are searched too, for sessions run with another config directory), and Codex holds its rollout file open. The collector must run in the same account. Codex records its context window; for Claude Code the window comes from the model named in the transcript, as a fallback: it is the model's published maximum, so if a session runs with a smaller one, set `window` on its row, which outranks it; and a model this release does not know, or more tokens than its window holds, shows tokens without a window. A transcript is taken only when exactly one runner and one record or rollout point to it, no other row would show the same file, and only if it is a regular file of the collector's account in a Claude Code or Codex store; otherwise the context shows as unknown, and nothing earlier is kept. As with a configured log, what leaves the machine from a transcript is counts, times and the **name of the model** it names, unless the owner also turns on activity lines.

### Show what each session is doing

On a split server the owner can turn on activity lines under **Account**. It is off until then, and the page says since when it has been on. While it is on, a collector sends for each session with a transcript (a configured `log`, or one found with `"findLogs": true`) one line of at most 120 characters: the first line of the latest reply, or a tool call's name with the description the assistant wrote for it. That description is free text from the tool's input and is treated like a reply; the command and every other argument of a tool are never taken, nor are prompts, reasoning or tool output. A line that names or shows a credential is replaced by **(withheld: it may hold a secret)**; long opaque words, e-mail addresses, the queries of links and the account name in home paths are removed. This is a filter, not a guarantee: leave the lines off if a stray private sentence on the board is not acceptable. Lines are not queued or written to disk on either side; the server keeps the latest one per session in memory, for two minutes without a repeat. **Turn off and delete the lines** erases them at once. A collector asks, without any text, before each report and sends lines only straight after a yes, so after you turn them off the most that can still leave a machine is a report already allowed, which may still be being prepared; the server discards it. An open board drops a line at its next refresh, and shows none while it is reconnecting. The standalone monitor does not offer them.

### Show waiting mail

With an OpenAgentInbox server that offers mail counts, create a mailbox for the collector, have the server's owner grant it counts, and add `"mailSeat"` (that mailbox) to the top level of `sessions.json`; add `"mailClient"` with the absolute path of `openagentinbox-client` if the collector service does not find it. At most once a minute the collector asks the client for unread and pending counts and the time of the oldest pending message, and matches them to rows by session name. No subjects, bodies or senders are read, and the credential stays with the client. An idle session whose oldest pending message is older than `staleSeconds` shows **Messages waiting**. With `"idleSeconds"` set, a session that has been idle with a message pending for at least that long, counted from the later of its last activity and its oldest pending message, shows **Idle with open work** instead; pending mail is the only open work the collector knows of. With `"contextTokens"` set, a session holding that many tokens shows **Context heavy**, whatever share of its window that is; so does one past `contextFraction` of its window. A seat the answer does not list shows its counts as unavailable.

## Show seats that were closed on purpose

If something on the machine closes idle sessions while their mail listeners keep waiting, have it append one line per closed session to a file: `NAME RFC3339-TIME [reason]`. A reason starting `lever:` means the session asked to close, `auto:` that it was closed for being idle. Add `"offlineLog": "/absolute/path"` to the top level of `sessions.json`. A row whose session is gone and whose listener waits then reads **Offline** since the latest line for its name, instead of **No runner on this host**. A name in that file with no tmux session is listed as **Offline** even if it never had a row, or its row was deleted or left the board when its session closed; the row keeps the model and context it last showed. Remove every line for that name from the file to stop listing it: the latest line is the one that counts. The collector sends the kind of reason and the time, never the text of the line. A line older than the last activity the collector saw is ignored, so a session that ran again and stopped without a new line reads **No runner on this host**. A run the collector never saw cannot be told apart.

## Register and run

**Try the release.** Extract the runnable ZIP and start the demo:

**Run as:** your own account · **Where:** the machine you build or try it on · **sudo:** no, do not use sudo

```sh
./run -demo
```

 Open **http://127.0.0.1:8812/start** for the guide, or **/sessions** for the 24-session walkthrough. The runnable ZIP needs no Go or Node installation.

**Monitor your own work.** From the release directory:

**Run as:** your sessions' account (e.g. `dev`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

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

**Run as:** your sessions' account (e.g. `dev`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
tmux list-panes -a -F '#{pane_id} #{session_name}'
```

**For scripts and agents (optional).** The first command below gives offline JSON capabilities (or GET **/api/discovery** on a running instance); the second, after registering, the first observed facts. [Agent onboarding](../AGENTS.md) includes retries, error handling, custom endpoints and the watch cursor workflow.

**Run as:** your sessions' account (e.g. `dev`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
harnessdoctor discover
harnessdoctor status --id ID
```

**From a public source checkout.** Install Go 1.22+, Node 24 and npm, then start from the checkout. The target builds the UI and local Go binary, then starts the live monitor. Register from another terminal. Source builds use portable paths by default.

**Run as:** your sessions' account (e.g. `dev`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
make start
/absolute/path/to/checkout/run register --harness codex --pane %N
```

**Installation paths.** The installer uses `~/.local/bin/harnessdoctor` and versioned application files under `~/.local/share/harnessdoctor/releases`. Installed configuration lives in `~/.config/harnessdoctor/sessions.json` and journal data in `~/.local/state/harnessdoctor`. XDG_DATA_HOME, XDG_CONFIG_HOME, XDG_STATE_HOME and HARNESSDOCTOR_BIN_DIR can override these locations. Reinstalling preserves user data. A portable start creates `config/sessions.json` on first use. Explicit inventory files must exist.

### What each session runs

For a row whose transcript the collector reads, the overview's **Model** column and the session's page show the harness version, the model and reasoning level of the latest turn and how long the session has been on them (**at least**, where the reading began later), the folder its harness is configured from, and how long the harness process has run. They come from the session's own records, not from its start command or a shared default, so a `/model` switch in one session shows on that row alone, at its next turn. Each is shown with what it was read from and how old that is, and as **unknown** where it could not be read. The state itself says what it was read from and when; a missing context figure or message count reads **unknown**, which is not zero. The configuration folder needs `"findLogs": true`; it is sent from your home directory as `~`.

The overview names the account by this folder. A login email is not sent unless you add `"configEmail": true` to the top level of `sessions.json`. It is then read for each Claude Code folder from the settings file Claude Code keeps for it (`.claude.json`), from which only that address is taken, and shown as **Config email**: it is the folder's login now, which is not always the account billed. Codex folders give none. Credential files are never opened.

`harnessdoctor census` adds the same facts to each harness it lists; it prints config emails only with `--emails`.

### Temporary jobs

A tmux session whose name contains `-gate-` is a temporary job, not a seat: `census` lists it with kind `job`, the overview marks it **job**, and when it ends its row leaves the overview instead of showing **Process stopped**.

## Read the board from a program

A program, such as an agent that watches the other sessions, can be given a key that only reads. In its account run `harnessdoctor reader pair https://SERVER`; it shows a code. The owner opens the page it names in a signed-in browser, pastes the code, chooses **Allow it to read the board** and gives the program the code the page then shows. `harnessdoctor status --json` prints the answer: `sessions`, for each row of the overview its `ID`, `Name`, `CLI`, `Host`, `State`, `Rule`, `Since`, `Activity`, `At`, `Window`, `Usage` (`Tokens`, `At`, `Model`, `Effort`, `Version`, `ModelAt`, `ModelSince`, `ModelOpen`), `Config`, `Started`, `FlagSource`, `FlagAt` and `Mail`, and `pullRequests`, the age counts of each configured owner with the names of repositories that have any, but no titles. The key can do nothing else: it signs nobody in, sends no observations and changes nothing. It is stored in `reader.json` (mode 0600) beside the collector's settings, and **Devices** lists it and revokes it. A server of an earlier release refuses to pair one and accepts none. If you go back to such a release, it drops stored keys when it next saves its pairing record, which the first collector request does; if it saved nothing before you upgraded again, the old keys work again. After a rollback and upgrade, look at **Devices**, revoke any key you do not want and pair anew any that is missing.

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
| Settings | `/settings/{section}`: `about`, `general`, `updates`, `security`. `/settings` goes to `about` |
| Onboarding | `/start` |

Search, status, harness and sort travel in query parameters, for example `/sessions?status=working&harness=claude-code&sort=context` or `/attention?q=approval`. Sort values are priority, age, context, name and active (last active, most recent first); `dir=asc` or `dir=desc` turns a sort around. Column headings set both. The home URL redirects to /sessions. Earlier fragment bookmarks migrate in browsers with JavaScript enabled. An unknown or currently unobserved resource returns HTTP 404. Worktree identifiers are derived from the checkout path and stay stable across branch changes at that path. Share a URL on the monitor host reachable by the recipient. Client appearance is a device preference.

## Connect your development machine

1. For advanced configuration, use `config/example.json` as a reference for the active inventory. Add one entry per session, using a stable ID, host label, harness name and an exact tmux pane ID such as `%12`. List the pane IDs under the identity that owns the tmux server.

   **Run as:** your sessions' account (e.g. `dev`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

   ```sh
   tmux list-panes -a -F '#{pane_id} #{session_name}'
   ```

2. Set `log` to the current session JSONL file or a stable symlink to it. The collector tracks the inode and byte offset. A file it has not read before that is longer than 4 MiB is read from its last 4 MiB, from the first whole line there, so earlier turns do not appear in the history. Point the symlink at the next session on rollover. For Claude Code, set `window` to the deployed model window. Codex can report the window in usage records. A value of zero leaves the window unknown.
3. Optionally set `processName` to the exact executable basename seen in the pane's process tree. With this setting a surviving shell can be distinguished from a surviving harness. Omit it for wrappers with changing executable names.
4. Configure the mail bridge below, then start the monitor. The process needs access to the selected tmux server, logs and the host's ps utility. One instance observes its local host.

   **Run as:** your sessions' account (e.g. `dev`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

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

Repository scanning is **off** until you turn it on, on the machine that runs the sessions and as the account that runs them (no sudo):

```
harnessdoctor repositories on
```

Turning it on sends your server the names of **local branches** in every repository your sessions use, including branches that are not checked out. `harnessdoctor repositories off` stops the sweep in progress, withholds the content of reports not yet sent, even if you turn it on again, and clears the server's view of that machine when the collector next connects; records already in the server's journal stay until retention removes them. A very large report is cut to fit, keeping unpushed work first, and says so; the counts per repository are taken before the cut; a name the server cannot accept is left out.

**Repositories** then shows, for each repository your sessions use, its local branches (merged into upstream main, pushed to a remote, or holding unpushed commits) and its worktrees: each session in one, with its harness and model, and the worktree's path, branch and machine. Worktrees with no session are folded away. A session is placed by the checkout set for it, or by its tmux directory, which need not be every worktree it edits. The account running a session, since when, and who worked in a worktree before are not recorded.

Turned on with this release or later, scanning also sends the **path of every worktree** of those repositories, with your home directory shortened to `~`; a worktree outside it is sent with its full path. **A machine where scanning was already on sends no paths** until you run `harnessdoctor repositories on` there again; `harnessdoctor repositories status` says which applies, and `off` ends both. The [facts about what a session runs](#what-each-session-runs), read from the session's transcript and process, are sent with the session whether or not scanning is on. **Upgrade the server before the collectors:** an earlier server refuses them, and the collector then leaves them out, trying again every ten minutes. In a split deployment, with `"repositoryRoots": ["DIRECTORY"]`, the collector also looks up to four folders below each for repositories somebody works in: one that has `.claude`, `CLAUDE.md` or `AGENTS.md`, or, with `"seatedAuthors": ["NAME"]`, a commit by one of those authors on a local branch in the last 30 days. Other clones are left alone. A committed `AGENTS.md` or `CLAUDE.md` counts too, so a clone of someone else's project that carries one is listed. One walk looks at 20,000 folders at most, and the page says when it stopped there, naming the root only where worktree paths are sent. Branch counts are of distinct branch names in each repository: a name held by several clones or machines counts once, as its copy with the most at risk. Clones, worktrees and idle worktrees are counted one by one. Where a machine's list of names was cut, the machines' counts are added and the row says so. The server's page has one row for each repository, by owner and name, so a branch name in an upstream and in a separately listed fork counts in each. Its **Harnesses** column counts the sessions whose folder, chart folder or worktree is in it, and those the server saw there before; open the row for the names. A worktree in a folder `work/NAME` or `worktrees/NAME`, with or without a suffix after a hyphen, counts for the session of that name, the longest name that fits; a folder such as `worktrees/zeo-ops` is placed under a session named `zeo` when none is named `zeo-ops`. The server remembers, for each collector, up to 100 names on each repository while it runs and the repository stays on the board; turning scanning off, or revoking the collector, removes the names only that collector reported from the page at once, and they are never written to the server's journal; a server restart starts the memory again from what is reported. A session placed by its worktree's folder name works there but has no running session in it, so that worktree can still be idle. The page updates as boards arrive, and each row says when it was last read. Why GitHub figures are missing is said once above the table; **Notes** holds what is particular to a row. For GitHub figures it uses `gh`, with the token file of an owner named in `githubOwners` where there is one. With `"retired": "FILE"`, JSON `{"retired":[{"repo":"NAME","successor":"NAME"}]}`, those projects are marked as retired and still listed. Folders below the roots are walked once a day. Sweeps are spaced five times further apart while the one-minute load is above 0.75 per core, and put off, for at most half an hour, above 1.5. A repository is named by its `upstream` remote on GitHub, else its `origin`; a copy of a fork joins the upstream when another copy on the machine names it. With `"chart": "FILE"` in the session inventory, it also reads the repository of each seat folder that org chart names, for seats that are not running too, and sends those seat names. The file is JSON, `{"seats":[{"seat_id":"…","desired_folder":"…","product":"…"}]}`; `name` and `desired_tmux` are also matched against session rows. A session that no folder places in a repository counts for the one repository whose name is its `product`. A row's own folder is read first. Each seat whose own folder is in no repository is listed with the reason: no folder known, not a checkout, or unreadable. One that a worktree's name or the chart's `product` still places is counted there, and stays on the list unless its reason is no folder known. Reading one folder is given ten seconds, so a folder the system holds back does not stop the others. All of it comes from refs, as of your last fetch; the collector never fetches and never reads a working tree on a schedule. A squash-merged branch shows as pushed, not merged.

Whether a worktree is clean is checked only when you ask, from inside it, at most every five minutes for each:

```
harnessdoctor repositories check
```

This is the one command that reads a working tree. It runs `git status`, which, as when you run it yourself, may start Git's built-in `fsmonitor--daemon` where the repository enables it (the daemon then runs outside the collector's priority and budget) and may run clean filters the repository configures, such as Git LFS. A hook program named in `core.fsmonitor` is not run.

**The GitHub CLI.** The server runs `gh` to read GitHub. A service's `PATH` often does not include it: set `"ghPath": "/absolute/path/to/gh"` in the server's inventory and restart. The path must be absolute and executable. It, every directory above it and every link on the way must belong to root or the server's account and be writable by their owner only; the same applies to a `gh` found on `PATH` when token files are used. A Homebrew `gh` usually fails this: install a copy in a root-owned directory. Access control lists are not examined. The server checks it at startup; if it cannot be used, the log and `/api/health` (`github`, signed in) say why, and no other `gh` is tried in its place.

**Every repository of an owner.** To list all repositories of chosen GitHub users or organizations on **Repositories**, whether or not anything is checked out, add this to the server's inventory and restart it:

```json
"githubOwners": [{"name": "your-org", "tokenFile": "/path/only/the/server/can/read"}]
```

Each token file holds one token and has mode 0600; the server refuses one that others can read. Give it a fine-grained token for that owner with read access only. Without `tokenFile` the server uses its account's saved `gh` sign-in; `GH_TOKEN` and `GITHUB_TOKEN` in the server's environment are not used. Because the answers include private names, the server reads them only when owner sign-in is required (`-owner-secret-file`); without it `/api/github` refuses and the page shows no listing. The server sends only GraphQL queries, every 15 minutes for each owner (sooner after a failure, later when GitHub's rate limit is spent), keeps the answers in memory and shows them to a signed-in owner: names, open pull requests with their titles (up to ten each), the last merge and check states, and for each repository how many open pull requests are older than 48 hours when read, with the age of the oldest. Age runs from creation or the last commit, whichever is later, so a comment does not restart it; beside it is the number with no update of any kind for 48 hours. The totals for an owner leave out archived repositories, whose pull requests cannot be closed without unarchiving; they say **At least** when something could not be read, or a repository has more open pull requests than the hundred read and these may be old too. These counts make a read dearer: about 22 points of GitHub's hourly GraphQL allowance for each page of 20 repositories (some 280 points for 250 repositories, four times an hour). Without a `tokenFile` that comes out of the allowance of the saved `gh` sign-in. A fine-grained token may not be able to read every check result; the page then says some facts are not readable and shows —. The last merge is taken from the five merged pull requests updated most recently.

**Resource budget.** One Git process at a time, at background priority (`taskpolicy -b` on macOS, `ionice -c 3` elsewhere, and `nice`), resting four times as long as each command ran. A repository is read at most every five minutes, a slow one less often, up to hourly. A sweep gets 30 seconds of Git run time: no command runs past what is left, and the rest continues later. While repositories are still unread the next sweep starts after 10 seconds instead of a minute, unless the load has put it off. A repository that could not be read at all is tried again after five minutes the first time, and then less often. Scanning runs apart from session sampling. **Devices** shows the collector's CPU, disk operations and Git time. `harnessdoctor repositories off` stops it.

Each session can set an absolute `checkout` directory (a subdirectory is fine). With an empty value, the collector asks tmux for the pane’s current directory. Multiple sessions in the same checkout share one row. A GitHub origin identifies repositories across separate clones. Local-only repositories use a hash of the common Git directory. Unresolved sessions appear in their own list. A local worktree count includes registered, non-bare, non-prunable worktrees of the observed clones. A check counts changed paths (an untracked directory counts once), excluding ignored files and submodules. Git 2.36+ and support for `git worktree list --porcelain -z` are required for local collection.

For GitHub.com metrics, install the GitHub CLI and check its sign-in under the daemon's account. The CLI must have read access to each monitored repository. The collector queries origin branch refs, open/merged/lifetime PR counts, latest PR by creation time, and the latest default-branch commit. Open PR links are associated by head repository and branch. A tracked origin upstream uses its remote branch name. An unpublished local branch is checked against its local name. Fork-to-upstream PRs and enterprise hosts are outside this release. GitHub failures preserve the last successful values for a continuously observed repository, with a timestamp and status. Commit SHAs, local branch names, worktree paths, counts and timestamps are recorded. Commit messages, file names, patches and PR bodies stay out of the journal.

**Run as:** the daemon's account · **Where:** the machine running the monitor or server · **sudo:** no, do not use sudo

```sh
gh auth status --hostname github.com
```

For worktrees on another monitored machine, configure one peer per host, for example `"peers":[{"name":"build-host","url":"http://127.0.0.1:18812"}]` for a tunnel to a second monitor. `GET /api/repositories/local` exposes local counts for discovered repositories. Peers need unique hostnames and an existing trusted connection. Remote counts cover participating hosts and their discovered clones. An unreachable, duplicate, stale or incomplete inventory shows an unknown count. Without peers the UI still shows GitHub branch counts independently.

Dostoevsky persists observation frames and the projection cursor on the repository-observations topic. The board shows the latest 96 observed changes across the workspace. Events between scans may be missed. Counts come directly from Git inventories and GitHub aggregates. The upstream latency histogram estimates median and P90 time from PR creation to merge for up to 50 recently updated merged PRs. Its duration buckets return percentile upper bounds. A 1,024-register HyperLogLog estimates distinct local checkout HEADs observed during the UTC day. Repeated observations of the same commit contribute once to the estimate. This measures checked-out revisions and carries no authorship claim. The current projection and sketch registers recover from the journal across restarts.

| Repository endpoints | Response |
|---|---|
| GET /api/repositories | Last scan, grouped worktrees, linked session IDs, GitHub facts, peer coverage, estimates and recent changes. With `?after=VERSION` (the `Version` of the board you hold) the answer waits for a newer board, at most 20 seconds |
| GET /api/repositories/local | Local reporting hostname, scan time, completeness and repository counts |

## What is recorded

Every published observation is a typed Go struct. The record includes operational identifiers, tmux session names when a collector follows its tmux server or discovers sessions, the model a session's transcript names, timing, process totals, counters, a rule ID and a 96-bit truncated SHA-256 fingerprint. With [repository scanning](#monitor-repository-work) on, reports also carry local branch names and the path of every worktree. Screen and message text are discarded at the collector boundary; the one exception is the [activity lines](#show-what-each-session-is-doing) an owner turns on, which are not part of these records. `ps` supplies command names and arguments, which are matched in memory to find harnesses and mail listeners. Arguments are never stored or sent; of them, only the seat name given to a mail listener can leave the machine, as a session name. `config/rules.json` contains ordered first-match regular expressions, each limited to the last non-empty lines of the screen. Rules change only with an upgrade. Direct terminal blockers take precedence over inferred states. Unavailable observations show as unknown. A repeated progress fingerprint is labeled **Possible loop** because a legitimate long-running command can look stationary.

The portable monitor samples each session one second after a working observation and two seconds otherwise, plus I/O time. A split collector instead sweeps all sessions every six seconds by default (`--interval`). Unchanged facts coalesce with a 15-second heartbeat. A single process census is shared across sessions. Usage tailing consumes complete lines, checks truncation and rotation, and checkpoints offsets with the observation. A file first seen with more than 4 MiB is read from its last 4 MiB; after that each sweep reads at most 4 MiB, so a burst can take several sweeps to catch up. Lines over 1 MiB are skipped. Codex input already includes cached input. Claude input, cache creation and cache reads are summed. Turn latency uses Codex task start/complete records or Claude user-to-next-assistant timestamps, where available. Tool-result messages can affect the Claude estimate.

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

Use Go 1.22+ for the daemon; its full verification needs Go 1.27+ and Rust 1.97+. Build and test with the commands below. The only daemon module dependency is the vendored Dostoevsky engine. The UI uses the supplied Next.js 16, React 19, TypeScript 5.9, Tailwind 4 and Lucide versions. Node 24 is needed only to rebuild the static export with `make web`. The daemon serves the resulting directory directly. For a browser smoke test, run the demo and execute `node scripts/browser-smoke.mjs` with Playwright available. CHROME_BIN, PLAYWRIGHT_PACKAGE and DOCTOR_URL can override the test environment. To look at the web app with a crowded fleet, run `make web && node scripts/seed-stress-fixtures.mjs` and open the address it prints: 1,040 made-up sessions and 90 repositories, held in memory.

**Run as:** your own account · **Where:** your build machine · **sudo:** no, do not use sudo

```sh
make build
make test
```

See [ACCEPTANCE.md](../ACCEPTANCE.md) for what has been verified and the fleet trials still open. The sketches under `upstream/` are separate proposed patches against the bundled Dostoevsky revision. The daemon consumes the unmodified engine.

The 0.1.0 API routes, inventory files and saved session links continue to work.
