# Harnessdoctor changelog

Dates are UTC. Historical entries describe their respective source versions.

## Unreleased

- Build the same web assets every time: a fixed Next.js build ID and a sorted list of embedded files. Two builds of one commit at one path now give the same binary on Apple Silicon. Builds at different paths still differ.

## 0.7.0-alpha.10 · 31 December 2026 · Source candidate e3b7

- Resume control writes under backpressure, share a bounded frame-count deadline and report the failure stage.
- Reuse pane placement for indexed updates. Poll metadata every 250 ms and defer ambiguous split-pane redraws until the timestamp bucket closes.
- Isolate disappearing Linux threads, skip empty fallback graphs and limit repeated macOS topology scans.
- Do not rescan every pane when tmux renames a window.
- Verify published releases: a PEM key, base64 signatures and `zeo.release-manifest/v1`, with the scripts that write and sign them.
- Separate outbox-only and audit-history qualification. Test sparse capture, delayed replies, grouped sessions and stalled writes.
- Read the release public key only from `/etc/ac.zeo/trust`. `scripts/move-release-key.sh` copies a key from the retired path after checking its fingerprint and leaves the old file.
- Stop the live feed from returning the browser to Settings at the next sign-in after signing out everywhere.

## 0.7.0-alpha.9 · 31 December 2026 · Source candidate a916

- Automatically attach to an existing tmux session on the selected server. Support standalone serving, named session failover and explicit polling.
- Bound repeat captures, track per-pane changes and target each stdin marker. Keep batches within 114 panes.
- Index configured panes and worktrees. Process changed rows through evidence, redaction, local history and relay without retiring omitted sessions.

## 0.7.0-alpha.8 · 31 December 2026 · Source candidate

- Monitor all sessions on one tmux server through one control connection. Bound large capture command lines and expose timeout reasons.
- Apply the Apple SDK fixes, test each system path, and align engine and UI package versions.
- Enforce the collector queue budget, support compatibility inventory reads and add real 74-session qualification with fresh cursor assertions.

## 0.7.0-alpha.7 · d719 · Source candidate

- Consolidated the collector, monitor, agent CLI and repository telemetry in Rust under one harnessdoctor executable with native Dostoevsky storage.
- Preserved the TypeScript dashboard and added live transitions, session filtering and repository scopes.
- Added migration checks, signed bundle verification and a managed qualification gate. Production activation stays blocked.
- See [the runner handoff](docs/Harnessdoctor-Runner-Handoff-d719.md) for prior iterations, compatibility gaps and platform tests. The original Unreleased notes below refer to the previous source tree.

## 0.6.9 · 31 December 2026

### Changed

- The upgrade command and the Settings upgrade job read the release key from `/etc/ac.zeo/trust/release-trust.pub` first, and from `/etc/harnessdoctor/release-trust.pub` where nothing is at the first path. An installed job does not change with an upgrade: install it again ([DEPLOYMENT.md](DEPLOYMENT.md#upgrade-from-settings)).

## 0.6.8 · 30 December 2026

### Changed

- An idle session that was cleared or has just started shows **Parked**, apart from idle sessions that still hold context. It is told from its transcript, for Claude Code and Codex.

### Fixed

- Registering a session, following tmux and remembering where a session is now leave alone an inventory that gives a name twice in one object. A rewrite could drop rows, and following such a file could crash the collector.

### Rust port (nothing that ships uses it yet)

- The Rust census crate can lock an inventory and replace it, keeping who may read it. Nothing runs it yet.

## 0.6.7 · 30 December 2026

### Changed

- **Licence: AGPL-3.0-only.** Harnessdoctor moves from the MIT license to the GNU Affero General Public License v3.0 only. This applies from here on. Releases up to 0.6.6, and their source tags, stay under the MIT license they were published with. Third-party components keep their own terms.
- **Each Settings section has its own address** (`/settings/general`, `/settings/about`, `/settings/updates`, `/settings/security`), and About is a section of its own. Old `/settings?tab=` links redirect to them. [ROUTES.md](ROUTES.md) lists every route.
- Settings, Updates says which upgrade jobs check a release's signature, in place of saying releases are not signed. A job installed from 0.6.6 or earlier checks checksums only: install it again.
- [DEPLOYMENT.md](DEPLOYMENT.md#move-the-server-to-a-new-name) says how to move a server to a new name without pairing machines again.

### Security

- **A release can be signed, and where the release key is installed only a signed one is installed.** Where `/etc/harnessdoctor/release-trust.pub` holds the release key, a current Settings job and `harnessdoctor-upgrade` install only what that key signed ([DEPLOYMENT.md](DEPLOYMENT.md#sign-a-release)). Where there is no key, `harnessdoctor-upgrade` changes nothing unless `--allow-unsigned-bootstrap` is given. The command installed by 0.6.6 and earlier checks no signature, so the step to this release runs as before.

### Fixed

- **The Settings upgrade never saw its request.** The job and the path that starts it now look in `live/` under the data directory. A server that already has the job installs it again and changes the watched path ([DEPLOYMENT.md](DEPLOYMENT.md#upgrade-from-settings)).
- **A full install from a release failed** with `missing built page attention`, from 0.6.4 on.
- "In state" starts again for an idle session that worked, or was cleared into a new session, between two looks. It could keep the earlier time, showing a session idle for an hour that had just been used.
- Discovery no longer drops found rows from an inventory that spells their list other than `discovered`: it adds to that list and writes it as `discovered`. An inventory that gives a name twice in one object, or has both `seats` and `sessions`, is left unchanged.

### Rust port (nothing that ships uses it yet)

- Reads a census's processes and what they run, judges the collector's reading against it, reads the tmux pane listing, runs the sweep's tmux calls and reads the screens, and puts these together as one look of the collector.
- The Rust census crate can write discovered rows into an inventory's text, as discovery does. Nothing writes the file yet. It keeps only the ends of a long standard error from a program it runs, as Go does.
- The Rust census crate can ask for mail counts and keep the answer, as the Go collector does. Nothing runs it yet.
- The Rust port reads the rows a sweep takes from an inventory as Go does, checking only the settings the sweep uses. Nothing runs it yet.
- The Rust port finds the sessions and seats an inventory lacks, as discovery does. It records nothing, and nothing runs it yet.
- The Rust port looks at tmux and the processes for discovery as the collector does. Nothing runs it yet.
- The Rust census command takes `--compare`, with `--expect` and `--show-logs`: it sweeps an inventory, sets it against the census and, where `findLogs` is on, says what each row's transcript holds. The Go command is what ships.

## 0.6.6 · 27 December 2026

- Nothing that runs has changed since 0.6.5: the server, collector, command line and web app behave as they did.
- The source gains Rust that nothing uses yet: the port finds which transcript a harness writes and drops one that two rows would show, and there are first parts, without keys or network, of signing in to GitHub as a GitHub App, reading a release manifest and checking a passkey answer. None of them checks a signature.

## 0.6.5 · 26 December 2026

- A release carries `health.json` (status, version, commit and release time), and [DEPLOYMENT.md](DEPLOYMENT.md#health-endpoint) shows how a Caddy front serves it at `GET /health` while the server answers. The server itself has no new route.
- The Rust port reads the local time zone as Go does. Nothing that ships uses it yet.

## 0.6.4 · 25 December 2026

- The web app has a new look: warm paper and ink, a dark theme, its own fonts and a dark side rail. Light is now the default, and the theme switch is in the top bar.
- Cmd+K, Ctrl+K or `/` searches pages, sessions and repositories, and is now the only search box. `?` lists the shortcuts.
- Large fleets stay readable: long names are bounded, the session table draws 100 rows and more on demand, the reasons sessions need attention are filter pills, a session's status history shows the ten newest changes, and nothing in the web app is set under 12px. With a harness chosen, the tabs and totals count only that harness.
- The side bar is Sessions, Repositories and Settings, with Devices on a server that collectors report to. Account and activity are tabs of Settings, stopped sessions have their own **Stopped** tab, and the Devices page has an Add device dialog with the connect and register commands.
- On a phone the top bar and tabs stay on one row and repositories show as cards. When the monitor cannot be reached, the page says so.
- Repositories leaves out the GitHub columns, and says why once, when GitHub is not connected.
- The web app and the server's own pages take their colors, borders and theme from the shared ZEO v1.2 token sheet, and Tailwind is no longer a dependency.
- A Google agy session shows **Working** while the footer under its input offers `esc to cancel`. The same words elsewhere in terminal output do not mark a session as working. Rules revision 2026-12-25.
- A transcript on a volume that does not answer (macOS withholding removable volumes from the collector, or a hung mount) no longer stops the collector. Each read has a two-second deadline, the row keeps what it last showed, the log says why, and every other session is reported.
- A Google agy row shows its model, reasoning level and context tokens from the conversation its process holds open, and a model switch in agy, Codex or Claude Code shows before the next reply.
- Settings, Updates & About shows the latest release (read from GitHub, cached six hours, with a Check for updates button) and, where an administrator has installed the upgrade job once, an **Upgrade** button. The server only writes a request; a root job (`upgrade-apply.sh`) fetches the release from the fixed GitHub address, checks it against its SHA256SUMS in a root-owned directory and runs `harnessdoctor-upgrade`, which keeps its backup, health check and rollback. The page shows the job's status. Releases are not signed, so the checksum shows integrity only.

## 0.6.3 · 22 December 2026

- A seat that was restarted in a new window of its tmux session, so that its old pane is dead and a live pane of the same session runs it, shows at the live pane. Before, the row stayed on the dead pane and the board showed the seat as gone (a Google agy session was missed this way). With two or more live panes in the session the row is ambiguous, as before.
- The collector's systemd user unit on Linux is named `ac.zeo.harnessdoctor.collector.service`, after the launchd label `ac.zeo.harnessdoctor.collector`. An account that already runs the earlier `harnessdoctor-collector.service` keeps it, so an upgrade or `collector pair` never starts a second collector; `harnessdoctor upgrade` restarts whichever unit the account has.

- The side bar and Settings name the newest version a paired collector reports next to the server's own, so an upgrade that reached one side but not the other shows at a glance
- Repositories: repositories that no session works in or was seen on are folded behind one line ("Show the 50 repositories no session works in") until asked for or a filter is typed; the totals still count them. Devices: a **Version** column says which version each collector reports, so an upgrade can be followed.
- Activity says which side was upgraded ("Server upgraded 0.6.0 → 0.6.1", "Collector upgraded ..."); the account page's note on activity lines is three short paragraphs, the same facts; on the overview, the counts on the filter tabs match what each tab lists (All sessions and Unknown no longer count offline sessions the list hides, Unknown counts the sessions with no runner it lists).
- Session overview: a session whose screen has not been recognized for three minutes or more is listed under **Needs attention** instead of the card saying nothing needs attention; the Model and Context columns show a dash, not "unknown" and an empty second line, where nothing was read; the filter tabs show how many sessions each holds.
- A Claude Code session waiting on its folder-trust question ("Is this a directory you created or one you trust?") shows **Waiting for approval**, not Idle, and a Google agy session on its sign-in screen (the URL to open and the code to paste) shows **Sign-in required**, not "Screen not recognized". Both are rules (revision 2026-12-10).
- A Google agy session whose process holds no log open still shows its model and when it started, instead of nothing. The census command gives no account for an agy log that two processes hold, and no longer carries an unused argument. A restarted agy process does not inherit the account or quota time its predecessor showed.
- The Rust port's second row: the `census` command (arguments, tmux sockets, running `ps` and tmux, exit status) is a `harnessdoctor-census` program held to the same cases as the Go command; Go still ships it. Rows 3 to 6 follow (session facts, the activity line, usage, following a transcript), each held to the shared cases and to the Go program on generated input; Go still ships.

## 0.6.2 · 10 December 2026

- A Codex session whose status line is cut by the pane width, or whose end is hidden, reads as working, as `Working (1m 15s` or `Waiting for background terminal (9m 35s`, instead of "Screen not recognized". A finished turn (`Worked for 17s`) still reads as idle.
- `register` records the tmux session of the pane. A row registered with an `--id` that another session was named could be moved to that session at the first check.
- Google agy is a harness the collector knows. A row that runs `agy` shows its model (the `--model` of the process), and where `"configEmail": true` is set, the account its log says it signed in with. A quota that its log says is used up shows the row as needing attention until the time the log gives, and the row's page says when it returns. The collector reads only the log the process holds open, never its token file.
- The Sessions page lists every seat the host closed on purpose as offline, from the host's record of closed sessions (`offlineLog`): a seat that never had a row gets one, and a row whose tmux session was closed stays as offline instead of leaving the board. Each says since when the host closed it and whether a closeout or the idle rule did, and a row that was seen keeps the model and context it last showed. A seat stays listed until every line for its name is removed from the record.
- A repository whose scan ran out of Git time is named by its owner and repository, read from its configuration file with no Git process, instead of by a hash.
- The log says which Git command of which repository ran slowly or failed, how long it took and how much of the sweep's Git time was left, so that a sweep that ran out of time can be read.

## 0.6.1 · 9 December 2026

- The Repositories table leaves out a column that no row has a figure for, instead of showing a column of dashes, and its totals no longer show a dash. The page lists repositories only: sessions that work outside any repository are not shown there.
- A figure nobody has reported leaves its cell empty in the Repositories table, instead of a dash.
- The Repositories table has one row for each repository, by owner and name, in place of a row per project. **Harnesses** counts the sessions that work in it or were seen on it, with the names on opening the row. A session can count in several repositories.
- A worktree folder named for a session counts for that session. A session in the org chart whose folder is in no checkout counts for the repository its `product` names, where exactly one has that name.
- The page updates as soon as the server publishes a board, and each row says when it was last read.
- Why GitHub figures are missing is said once above the table, not in every row. **Notes** holds only what is particular to a row.
- A repository that could not be read was also marked **No GitHub remote**. It now says its remote has not been read.
- While repositories are unread, the next sweep starts after 10 seconds instead of a minute, so the first reading finishes sooner. A repository that could not be read is tried again after five minutes the first time.
- The collector logs when reading repositories has not finished after three minutes, for example while the system waits for permission to read a folder.
- A model switch in a Codex session shows at once. The model is read from the newest of the turn's own record and the thread's settings record, which is written when the settings change, so the Model column no longer waits for the next turn.

## 0.6.0 · 9 December 2026

- The Repositories page opens on one table, a row per project (every repository of one name, whoever owns it): seats, unpushed and local branches, merged and not deleted, branches on GitHub and on forks, open pull requests, the oldest one's age, last push, last merge, local copies, worktrees, idle worktrees, last scan and notes. Every cell holds one value and each total is the sum of its column. A row opens to its repositories by their full names. Seats with no repository are a flagged row with each reason.
- The server reads a repository with the token file of its owner where `githubOwners` names one, and asks about the same project under the other owners every half hour.
- A repository's counts are taken before any list is cut to fit. Unpushed commits are counted from one Git listing, so a repository with many branches is no longer left uncounted. A repository that cannot be read is listed with the reason.
- With `"chart"` or `"repositoryRoots"` in `sessions.json`, repositories of seats that are not running are read too, and each seat without a repository says why. Reading one folder is given ten seconds.
- A repository is named by its `upstream` remote on GitHub, else its `origin`. The server asks GitHub about one repository at most every five minutes. **Upgrade the server before the collectors.**
- Branch counts are of distinct names across every clone and machine, as the copy with the most at risk; where a list was cut, machines are added and the row says so. The page also says when the folder search stopped at its limit, calls local totals complete only where they are, and drops retired marks when the list is taken out of the inventory.
- **Offline** sessions are no longer listed among the others on **Session overview**. The **Offline** filter or a search shows them; a page drawn without JavaScript offers only the search.
- Pages drawn without JavaScript listed **No runner on this host** under Attention; the live board never did.
- The **Messages** column is hidden while no session has a message reading.
- A row whose pane was gone started **In state** again after one moment in which the process table could not be read. Its time is now kept.

## 0.5.4 · 8 December 2026

- A row lost its context use whenever the collector could not look up its transcript for a moment (the process table or a start time could not be read). It now keeps the last reading for up to two minutes, then shows **unknown**.
- Each line the collector writes to its log now starts with the time, in UTC.
- A Claude Code session waiting on a question with choices showed **Unknown**, **Screen not recognized**. It now shows **Awaiting approval**.
- A seat that was closed on purpose showed **No runner on this host**. With `"offlineLog"` in `sessions.json` naming the host's record of closed sessions, it shows **Offline**, why in general terms, and since when. Upgrade the server too, or the label is missing.
- A session restarted in another harness under the same name was still shown as the old one, and a closed tmux session stayed on the board as **Process stopped**. A Codex or Claude Code row now shows what runs in its pane, and a row whose session is closed on the same tmux server leaves the board until the session is back.
- The Rust port begins: the machine census is ported as a library and held to the same cases in `contracts/v1` as the Go program, which is still what ships. `make verify` now needs Rust 1.97 or later.
- A server whose data disk filled for a moment refused every collector with 503 until it was restarted, which left the whole board stale. It now writes its state again at the next request and carries on as soon as the disk takes writes.
- The collector no longer drops observations the server has not acknowledged. Its outbox used to cut the oldest by size or age during a long outage and report them lost; it now keeps them all, logs an ALERT while it is over its budget (`--outbox-bytes`) and resumes sending from the last acknowledged one; only an observation the server refuses outright is still discarded. The disk keeps 64 MiB free for acknowledgments: below it new observations are refused, the collector goes on delivering instead of stopping, and says so. `--outbox-age` no longer has any effect. `tests/outage-accounting.sh` checks lost and duplicate ids after an outage.
- On Linux the server upgrader holds its one-at-a-time lock on an open file (`flock`, from util-linux): making a directory is not exclusive with every `mkdir` program. It still takes the directory lock that earlier versions use, and makes an older installed command non-executable while it runs. Until the installed command is from this release, run only one upgrade at a time on Linux, and use this release's own `upgrade.sh` for the upgrade to it: see [Upgrade](DEPLOYMENT.md#upgrade).
- Each session shows what it runs: harness version, the model and reasoning level of its latest turn and since when, the folder its harness is configured from, and how long the process has run, read from the session's own records; what cannot be read says **unknown**. Every state says what it was read from and how old that is, and a missing context figure or message count reads **unknown**. The read-only board key and `census` give the same. The login email in a Claude Code folder's settings is sent only with `"configEmail": true`, shown as **Config email**. Upgrade the server first.
- A server whose journal reached its budget rewrote the whole journal every two minutes, and answered no request while it did. It now cuts to three quarters of the budget, so a rewrite is rare, and, for age alone, waits until the oldest record is a tenth past the kept age (about 33 days with the default 30). It counts what the records themselves take on disk, leaving out superseded state that any rewrite drops, so it removes no more history than the new size needs. A rewrite still holds requests while it runs.
- A repository's page lists each session in it with its harness, model, worktree path, branch and machine, and folds worktrees with no session. Worktree paths are sent too, home shortened to `~` and others in full, once `harnessdoctor repositories on` is run with this release; a machine where scanning was already on sends none until then. the model is sent with each session. Upgrade the server first. Links to a worktree on a server change once, so that two machines with a worktree at one path each have their own page.
- A tmux session whose name contains `-gate-` is a temporary job: `census` gives it kind `job`, and when it ends its row leaves the overview instead of showing **Process stopped**.
- A program can be given a key that only reads the board: `harnessdoctor reader pair https://SERVER`, allowed once by the owner, then `harnessdoctor status --json`. See [Read the board from a program](docs/using.md#read-the-board-from-a-program).
- Two limits can be set in `sessions.json`: `contextTokens` flags a session holding that many tokens (**Context heavy**, the new name of **Context nearly full**), and `idleSeconds` flags a session idle that long while messages wait for it (**Idle with open work**). Upgrade the server too, or the new label is missing.
- The owner can turn on activity lines under **Account**: each session then shows what it is doing, one line of at most 120 characters from the last reply or tool call in its transcript. Off by default. Lines that look like they hold a secret are withheld, but no filter catches everything. Upgrade the server and the collectors: see [Show what each session is doing](docs/using.md#show-what-each-session-is-doing).
- **Repositories** shows, for each repository of a configured owner and for the owner, how many open pull requests are older than 48 hours, measured from creation or the last commit, the age of the oldest, and how many have had no update for 48 hours.
- A server upgrade that cannot read the pairing record now stops before it touches the running server. It used to stop it first and then report **ROLLBACK FAILED**. The installed `harnessdoctor-upgrade` has this check once this release is in; for the upgrade to it, run the release's own `upgrade.sh`.

## 0.5.3 · 3 December 2026

- A Codex or Claude Code session whose harness has exited, leaving a shell in its pane, is shown as **Process stopped**.
- A session that is gone while its seat's OpenAgentInbox mail listener still runs is shown as **No runner on this host**. Upgrade the server too, or the new label is missing.
- With `"discover": true` the collector adds sessions and listener-only seats that nobody registered: see [Find sessions without registering them](docs/using.md#find-sessions-without-registering-them).
- `harnessdoctor census` prints what runs on the machine, read apart from the board, and `census --compare` names every seat on which the two disagree.
- The collector now reads process arguments, to find mail listeners. They are not stored or sent.
- With `"findLogs": true` context use needs no configured log: see [Show context use without configuring logs](docs/using.md#show-context-use-without-configuring-logs). Claude Code windows come from the model; side conversations no longer count as the session's context.
- A collector reports every session under its machine's own host name, whatever name a row was registered under.
- With `"mailSeat"` the collector shows unread and pending mail per seat, from an OpenAgentInbox server that offers counts: see [Show waiting mail](docs/using.md#show-waiting-mail).

## 0.5.2 · 29 November 2026

- A hand-registered session is found by its tmux session name, so a recreated pane is no longer shown as **Process stopped**.
- **Last active** comes from tmux's own activity time when the pane is alone in its window, or the transcript's if later; otherwise from a changed screen or new usage. Sweeps that cannot read a session no longer count as activity.
- **In state** is kept through unreadable sweeps and collector restarts, if the session then reads as it did before.
- When tmux cannot be read, the collector logs why once and the overview says the collector is degraded.
- A single screen that cannot be captured is logged on the collector's machine.
- With following on, a hand-registered session whose pane exits is no longer retired while the same tmux server runs: it keeps its settings and history and moves to its session's next pane. After tmux itself restarts, a row whose session is not back yet waits under `parked`, as before.
- Before taking a following collector back to 0.5.1, switch following off first: see [Upgrade](DEPLOYMENT.md#upgrade).
- Upgrade the server with or before the collectors. An earlier server accepts their reports but has neither the degraded notice nor the wording of the new reasons.
- Incomplete demo data that an earlier release wrote under other sample session names is refused. Use an empty data directory.

## 0.5.1 · 29 November 2026

- The first sign-in needs only a browser. The administrator runs `sudo harnessdoctor-upgrade setup` on the server, opens the single-use link it prints and chooses a username and password; nothing is installed on your computer. The same command replaces a forgotten password and signs everyone out.
- `/login` shows that command, with CLI codes and `claim` under **Other ways to sign in**. A new server's `/login` no longer lists collector setup steps.
- `login` refused in the account that runs your sessions says in one line to use a browser.
- The sign-in form sits in the middle of wide screens.
- The sign-in pages load their fonts and have a tab icon before you sign in.
- A setup link pasted into an open setup tab fills the form.

## 0.5.0 · unreleased

- `/login` is a username and password sign-in for the owner. Choose them after the first sign-in or under **Account**; signing in with a code from the CLI stays available.
- The page says when your session expired, returns you to the page you were on, and **Account** has sign-out.
- Setup is shown only while the server has no owner.
- Rolling back to a release before 0.5.0 is not supported. If it is done, rolling back to 0.4.4-hotfix.1 and upgrading again keeps the password, unless **Sign out everywhere** was ever used while a password was set; then sign in by code and choose a new one.
- The server inventory can name `gh` by absolute path (`ghPath`). The server checks it at startup and its health report says when GitHub cannot be read.
- With no collector paired, signing in opens **Connect your first machine** with its command ready, and the empty pages link to it.
- The command panels say which account to use.
- Refusals name the account, the next step and the reason.
- Every shown command is labelled with the account, the machine and whether it uses sudo.
- Account commands refuse to run as root, and `collector pair` refuses beside a sign-in CLI.
- An older collector CLI is asked to update before it can pair, and keeps its slot.
- Devices is a short list in plain words with one **Add a device** button; expired and revoked devices are folded away.
- `harnessdoctor collector start` runs the service for an existing pairing without pairing again.
- `collector pair` sets a revoked credential aside by itself and pairs again.
- The installer prints the real server address and says what an existing pairing needs.
- The server says a device is revoked only to a request signed with its key.
- The sessions table sorts by clicking a column heading, including **Last active**, in either direction.
- The server can list every repository of chosen GitHub owners, with open pull requests, the last merge and checks.
- Repository views show a session under its current name, and name sorting uses it.
- A hand-registered row waits for its session after a tmux restart instead of being dropped.
- A collector can follow its tmux server: with `"follow": true` in its inventory it adds new sessions, shows renames and retires panes that have exited. Upgrade the server first.
- A repository clear that cannot be saved is retried before any newer report is queued.
- On opting out, change history recorded before changes were attributed to a collector is dropped.
- The standalone monitor drops history from before the last opt-out.

## 0.4.4-hotfix.1 · 26 November 2026

- Fixed: every session showed **Unknown**. tmux dropped the `%` from the label on each captured screen, so no capture was matched to its pane.
- Fixed: without a message service, a session at its prompt showed **Unknown**.
- State rules match current Claude Code and Codex screens. **Unknown** says why, and the overview says when most sessions are unknown.
- Repository scanning no longer reads working trees. It reads refs, one Git process at a time at background priority, and is off until `harnessdoctor repositories on`.
- **Repositories** shows local branches, including ones that are not checked out, as merged, pushed or unpushed, and which worktrees have a live session. Their names are sent to your server; large lists are truncated. Cleanliness is checked on request.
- **Devices** shows the collector's CPU and disk use.
- Repository reports and the server's board are size-bounded. A request the server refuses is split or dropped and counted, so it cannot hold back session states.

## 0.4.4 · 25 November 2026

- **Devices** replaces Collectors and Owner access. Adding a device is one guided page with one command, a stepper, live progress and an activity feed.
- Codes are accepted from pasted commands, errors name the next action, and `harnessdoctor claim` prints one link for the first claim.
- Collector onboarding finishes when the first sessions arrive. The sidebar shows device status and no longer wraps.
- Fixed: a collector started without a UTF-8 locale, as under launchd, reported every session as stopped.
- `collector pair` also registers running tmux sessions and starts the background service.
- Profiles live in one place for every launcher; older files move there.
- The server upgrade requires root, trusts only root-owned settings, rolls back after any failure past the stop and installs the next upgrade command. The sign-in CLI is not self-upgraded.
- Installing never replaces a sign-in CLI unless `--replace-sign-in-cli` is given.
- The server upgrade checks that its base directory is protected and that approved pairings are unchanged.
- The upgrade reads the pairing record as the service account, with `harnessdoctor count-pairings`, following no links.
- The same version reports success only when it is serving. Two copies of a profile or inventory block the move and any install.
- A failed rollback stops, deletes nothing and gives the steps. The upgrade checks every path it trusts, repairs its own command and checks restored data ownership.
- The old config directory becomes a link, so older launchers share one inventory.
- The server serves a verified installer. `harnessdoctor upgrade` and `harnessdoctor-upgrade` upgrade with a backup, a check and rollback.

## 0.4.3 · 25 November 2026

- Sign-in and pairing use a double handshake: the CLI shows a code for the browser, and the browser shows a code for the CLI. The password form, the pairing token and the separate approval step are removed.
- Collector credentials (`collector pair`), including those from 0.4.2, only send observations. Owner CLI credentials (`login`) only sign in browsers. A signed-in owner approves either.
- Claiming a server needs a signature from its recovery key file. An upgraded server starts unowned.
- Authorized sign-in requests have their own bounded allocation and are not evicted.
- Onboarding says which credential is safe where. `login` refuses to create or use `owner.json` inside tmux, or in an account with a collector or registered sessions, unless `--same-account` is given. The separate collector account is withdrawn.
- The recovery key must be 64 hexadecimal characters and is never typed or sent.
- `--harness` accepts any name and defaults to `none`.
- Onboarding on `/start`, in `/api/discovery` and in the README describes the same commands for people and agents.
- A paired device that has never sent observations is listed as paired and is not reported stale.
- Revoking a device ends the browser sessions it opened.
- Approving a device never creates an owner session, and pairing completes only while the approving session is active.
- **Add a device** reserves a place for an enrollment before the CLI starts (`--slot`).
- The approval page states what a request grants, and pairing an owner CLI takes an explicit choice.
- The server logs when ownership is claimed, and `/api/health` reports `owned`.
- The profile directory is kept private, `--tmux-socket` optionally selects a tmux server, and registration keeps an inventory's permissions.

## 0.4.2 · 25 November 2026

- The correct owner key is accepted while wrong keys are throttled, so other callers cannot lock the owner out.
- Agent instructions describe the HTTP 401 response of an authenticated server and the owner's sign-in route.
- A recovery that starts partway through a trimmed journal is reported in `/api/health` and on the attention page.

## 0.4.1 · 25 November 2026

- Direct external listeners require TLS. Loopback behind Tailscale Serve remains the default. External HTTPS sessions use Secure cookies. Owner login is throttled, and the owner can sign out one or all browsers.
- Pending approvals expire at the original token deadline. Re-pairing an expired device preserves its identity and outbox. Remote status explains when an owner sign-in is needed.
- Compaction pins collector message identities until the delivery offset is durably acknowledged. If a trimmed store’s projection checkpoint is rejected, the server replays the retained journal from its first available record.
- Generated session IDs distinguish collectors. Explicit conflicts appear on the attention page while other events in the batch proceed. Session lists, details and watch results show collector staleness and revocation.
- The collector preserves branch identifiers with punctuation and non-ASCII characters, isolates invalid observations and retries individual panes after a grouped tmux failure.

## 0.4.0 · release candidate · 25 November 2026

- Split host-side tmux, process, usage and Git observations from the server's durable journal, GitHub queries, sketches, alerts and dashboard. Added standalone collectors for Apple silicon and Linux AMD64/ARM64.
- Added owner sign-in, exact Host checks, CSRF-protected forms, ten-minute enrollment tokens, two-sided code comparison and immediate revocation. Ed25519 signatures cover method, route, device ID, timestamp, nonce and body digest.
- Added a bounded Dostoevsky outbox with ordered batches, persisted acknowledgments, explicit drop counts and restart-safe deduplication. Added server retention, stale collector attention and a privacy-schema regression test.
- Fixed installer reuse of incomplete releases, invalid or duplicate inventory panes, and omitted session history and chart points on direct HTML loads.
- Adopted the build host's age-audited lock and an offline-capable verification gate. See DEPLOYMENT.md for operating instructions.

## 0.3.0 · 25 November 2026

**Human onboarding.** A first live start creates an empty inventory with working thresholds. The monitor prints its /start URL. The browser guide covers installation, choosing Codex or Claude Code, registering a tmux pane and opening the session. Demo and live workspaces are labeled separately. The portable release still runs directly from its extracted directory. The optional per-user installer makes the launcher available from any checkout, installs into a versioned directory without sudo, and separates installed configuration and journals from application files.

**Agent onboarding.** The discover command and GET /api/discovery expose versioned capability metadata, supported harnesses, CLI examples and read-only endpoints. The register command accepts an explicit pane or the current TMUX_PANE, verifies that tmux can see it, assigns a stable session ID and returns machine-readable status and links. Repeating the same registration is idempotent. Conflicting IDs or panes fail explicitly. Inventory updates use a file lock, an atomic rename and preservation of existing settings and records. The live daemon watches the inventory, joins its previous collectors and reconciles added or removed sessions. Invalid updates leave the last valid collectors running. The status command verifies a live daemon or reads a session and reports failures with a nonzero exit code. The repository includes agent instructions and a copyable first-run workflow.

**Public distribution.** Records Dreamhuggers Pte. Ltd., Singapore, as the company behind the project and rodriveracom/harnessdoctor as its intended repository. Retains contributor attribution and the MIT project license, adds dependency and font notices, and declares MIT in the UI package metadata. The public source export excludes the operator's intake brief and upstream Git bundle. Tagged-release tooling builds a source archive and runnable distribution for Apple silicon, Linux AMD64 and Linux ARM64.

## 0.2.1 · 25 November 2026

- Replaced fragment-based screen navigation with Go-served HTML documents for the session overview, attention queue, session details, repository directory, repository details, individual worktrees and settings. Each document includes its title, resource data and navigation before JavaScript runs.
- Added clean permalinks, native navigation, shareable search/harness/status/sort parameters, repository-scoped worktree URLs, canonical redirects and HTTP 404s for resources outside the inventory.
- Migrated earlier fragment bookmarks in JavaScript-enabled browsers. Verified direct HTML reads with JavaScript disabled, independent tabs, refresh, Back/Forward, filters, old bookmarks and error responses.

## 0.2.0 · 25 November 2026

- Linked sessions to their configured checkout or their tmux pane's current directory. Discovered shared Git directories and linked worktrees, deduplicated sessions sharing a checkout, and tracked branches, HEAD SHAs, commit times and changed path counts. Classifies changes as source, tests, documentation, infrastructure or other files. Git paths and diff contents stay out of the journal.
- Added a repository directory, repository details, checkout information on the session page, and session-to-repository navigation. Added repository and local-inventory APIs and a three-repository demo.
- Added read-only GitHub.com queries through the GitHub CLI for remote branches, open/merged/lifetime PR counts, the latest PR and creation time, the default-branch commit, and same-repository open PRs for monitored branches. Retains the most recent successful values when a continuing repository becomes inaccessible.
- Counted monitored worktrees on configured peers. Reports unknown coverage for missing, stale, duplicate or incomplete reports. Remote worktrees and GitHub branches have distinct fields.
- Added a Dostoevsky repository topic, checkpoint recovery and the latest 96 observed changes across the workspace. Added a daily distinct-checkout-commit estimate using HyperLogLog and estimated median/P90 time to merge using the upstream latency histogram. Estimates apply to observed revisions and the current merged-PR sample.
- Verified real Git worktree ownership and changed-path classification, peer freshness, sketch recovery and daily rotation, browser navigation and opening a 0.1.1 journal. GitHub responses were tested with fixtures.

## 0.1.1 · 25 November 2026

- Adopted “harness” for the coding tool and “session” for a monitored instance throughout the main UI. Added /api/sessions, the sessions inventory key and related CLI terminology. Kept the 0.1.0 APIs, inventory names and links compatible.
- Redesigned the overview around activity grouped by harness and a list of conditions needing attention. Added shortcuts to affected sessions, readable diagnoses with suggested next actions, context-window percentages and expandable transition evidence. Updated the demo to use project-style session names.
- Reviewed desktop light/dark layouts and the phone attention queue. Tested the issue-to-diagnosis flow, search, appearance persistence, compatibility and responsive layout.

## 0.1.0 · 25 November 2026

- Created the MIT-licensed Go monitor around the supplied Dostoevsky revision. Added a read-only tmux collector for Codex and Claude Code, ordered versioned screen rules, process-tree sampling, incremental usage-log parsing and optional mailbox observation. The collector persists classified facts and fingerprints while discarding screen and message text.
- Added working, idle, unknown, stale, permission, sign-in, quota, high-context, possible-loop and stopped-process conditions. Recorded state transitions, rule evidence, context trends, activity times, process facts, usage and mail counts.
- Implemented durable observations, bounded in-memory history, a validated projection checkpoint, replay after restart, cursor-based HTTP long polling, health/version endpoints and a sortable terminal board.
- Added sustained-condition alert delivery with idempotency keys and persisted delivery tracking. Exposed the optional OpenAgentInbox bridge contract.
- Built the static Next.js/React/TypeScript/Tailwind board using local Dreamhuggers design assets and fonts. Added the session directory, attention queue, detail charts and timeline, search/sort controls, system/light/dark appearance, mobile layouts and a 24-session walkthrough.
- Packaged source, platform binaries and test receipts. Prepared six independent upstream Dostoevsky proposals covering approximate counts, membership, similarity, duration distributions, heavy hitters and decay. Their patches and benchmarks are included separately from the engine used by the daemon.

## Deployment acceptance

Real-fleet classifier calibration, installed mailbox integration, authenticated GitHub access, remote-host coverage and the production ARM performance targets require deployment-specific measurements. See ACCEPTANCE.md for the distinction between local test results and fleet acceptance.
