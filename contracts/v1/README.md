# Contracts, version 1

Behaviour every implementation must show, as data. A case never depends on message text: states and rules are closed codes.

## `collector/places.json`: where a session is

Input: inventory `rows` (as stored), the tmux `server` identity and its `panes`. Expected, for each row `id`: the `pane` it is in, or a `rule` saying why none. A row with `rule` `""` was found.

## `collector/times.json`: activity and time in state

Input: successive observations of one session. `activity` is tmux's time of the last output, 0 if unknown. `restart` means the collector is restarted before that step. `lost` means the observation of that step was not stored. Expected after each step: `since` and `activity`.

## `collector/held.json`: the held-times file

Input: the text of the `file`, null where there is none. Expected: in `want` the file written back from what was read, byte for byte; a new one is readable by its owner alone.

## `collector/follow.json`: hand-registered rows while following

Input: an `inventory`, the tmux `server` identity and its `panes`; `active` marks the pane its session shows. Expected: the `sessions` rows in order, and the IDs of rows `parked` after a tmux restart until their session is back. A hand-registered row is never removed while the same tmux server runs.

## `collector/records.json`: recording where sessions are

Input: inventory `rows` and, by ID, the `places` a sweep found. Expected: every row's `pane`, `session` and `tmux`. A row changes in all three or in none.

## `collector/captures.json`: a screen that cannot be captured

Input: how capturing failed after tmux listed the pane (`timeout` or `error`). Expected: the `rule`.

## `collector/census.json`: what is running on a machine

Input: the tmux `panes` (session, pane, first process, whether dead) and the process table. Expected: each session's panes and harness processes, the harness processes outside every pane (`headless`, with the `seat` whose mail listener started them), the seats with a mail `listener`, and for each name the census's kind and runner in `seats`. Only the topmost harness process counts. A session whose panes are dead or hold only shells is `stopped`; one with something else but no harness is `unclear`; one whose pane is another seat's mail listener is a `helper`.

A session whose name contains `-gate-` is a temporary `job`, not a `seat`.

## `collector/agreement.json`: the board and the census

Input: inventory `rows`, tmux `panes` and the process table of one machine. Expected: for each seat the `state` the collector reports and the runner the `census` finds. Every seat must also agree.

## `collector/discovery.json`: rows for what nobody registered

Input: inventory `rows`, tmux `panes` and the process table, in which a `foreign` process belongs to another account. Expected: the rows to `keep` (a session with a harness that no row covers) and the `passing` rows (a seat with only its mail listener), as ID, harness and pane. A restarted or renamed seat is not a second row, and the recorded number of a pane that is gone blocks nothing.

## `collector/lookup.json`: a transcript lookup that could not be made

Input: a row's last reading `prev` (`tokens`, `at`, `window`) and the `lookup` of its transcript in this sweep: `none` (made, and found no transcript), `unknown` (the harness's start time could not be read) or `no-table` (the process table could not be read, for a collector that finds transcripts), and `unreadableFor`, the seconds since the first sweep of an unbroken run of lookups that could not be made. Expected: the `tokens`, `at` and `window` the row shows. A lookup that was made and found nothing shows nothing, as after /clear or a restart before the first reply; one that could not be made keeps what was last read for less than 120 seconds and then shows nothing, because the session can have been restarted unseen. A lookup that is made ends the run. The run is not stored, so a restarted collector starts a new one.

## `collector/liveness.json`: a harness that is not in the recorded pane

Input: inventory `rows`, tmux `panes`, whether tmux runs at all (`noTmux`), the process table, or none (`noProcesses`). Expected: each row's `state` and `rule`, and its `pane` after the sweep. A harness anywhere in the session, or started by the seat's listener, keeps the row from being stopped.

## `collector/listeners.json`: which processes are mail listeners

Input: a `command`. Expected: the `seat` it listens for, or none.

## `collector/mail-counter.json`: asking for mail counts

Input: `steps` at `after` seconds from 2026-01-01T00:00:00Z, each with the mailbox `seat` asking and what a fake client prints (`stdout`, followed by `pad` spaces, and `stderr`) and its `exit` status; `client` names another program, and `absent` is one that is not there. Expected, by step: `want`, whether the client was `asked`, the counts by mailbox in `seats` or null, and the `error`, empty where there is none.

## `collector/mail.json`: mail counts

Input: an `answer` of the mail-counts command, the time `at` and the `stale` limit in seconds. An answer needs its own time, a time for pending mail and none without it, and each mailbox once. Expected: `rejected`, or the counts by mailbox in `seats`, and in `want` the state of an idle row of each name. A mailbox that is not listed is unknown, not empty.

## `collector/facts.json`: what a session runs

Input: the harness `cli`, transcript `lines`, and in `held` a model already noted by a release that recorded no time for it. Expected: the `model`, reasoning level `effort` and harness `version` of the latest turn, `""` where unknown, the time `at` of the record naming them, the time `since` which that model and level have run unbroken, and `open` where they may have run before it. A subagent's turns are not the session's.

## `collector/screen-rules.json`: what a screen says

Input: a `screen`, matched against the rules of `config/rules.json`. Expected: the `state` and `rule` of the first rule that matches its last lines, or `unknown` and `screen.unrecognized`. Only the Rust port runs these; the expected values are what Go's `regexp` gives.

## `collector/rules-file.json`: reading a rules file

Input: the text of a rules `file`. Expected: `refused`, or its `revision` and each rule's ID, state, `lines` and whether its pattern is found in `ab`, newline, `ready> `. Only the Rust port runs these; the expected values are what Go gives. The port also refuses some files Go takes, such as one with a name twice.

## `server/sources.json`: what a state was read from

Input: the state's `rule`. Expected: the `source` shown, and as `time` the reading it is dated by: the row's own (`at`), the transcript's latest usage (`usage`), or when the state began (`since`).

## `collector/usage.json`: context from transcript lines

Input: the harness `cli` and transcript `lines`. Expected: the context `tokens` and `window`; zero is no known window. Where a case gives `model`, the model named by the latest reply or turn, `""` for text that is no identifier.

## `collector/hosts.json`: which machine a session is on

Input: the name `measured` from the machine and the one `recorded` in the row. Expected: the host reported.

## `collector/runners.json`: a session with no pane

Input: why no pane was found (`place`) and whether the seat's mail listener is running (`listening`). Expected: `state` and `rule`. A seat whose only trace is its listener is `no-runner`, never `gone`.

A Codex or Claude Code row whose pane is alive but holds only shells is `gone` with rule `harness.exited`.

## `collector/offline.json`: a seat closed on purpose

Input: the host's record of closed sessions as `log` lines (`NAME RFC3339-TIME [reason] [screen=PATH]`), the `seat`, the row's `state` and `rule`, and its last seen `activity`. Expected: `state`, `rule` and `since`, zero where the row is left alone. Only a `no-runner` row becomes `offline`, and not by a record older than its last activity: that session has run again. The latest line wins; a reason starting `lever:` is `offline.closeout`, `auto:` is `offline.idle`, anything else or none is `offline.shutdown`. No text of the line is sent.

## `server/retention.json`: when the journal is cut

Input: the journal `size` and its `limit` in bytes, the size the last rewrite left, `rewritten` (zero if none), the age of its oldest record `oldestHours` and the kept age `ageHours`. Expected: whether a trim is `due` and, if so, the `target` size it cuts to. A trim that is not due changes nothing.

## `collector/activity.json`: the one line of session text

Input: in `lines`, any `text`; in `entries`, one transcript `entry` of a `harness`. Expected: the `line` that may leave the machine, `""` for none. A line is at most 120 characters. A tool call gives its name and the free-text description in its input; prompts, reasoning, tool output, the command and every other argument never become a line. In `consent`, `steps` happen in order: `owner` turns lines `on` or `off`, `revoke` revokes the device, `on-without-grant` is a stored on state lacking a grant, or `report` sends that text with the grant `current`, `earlier` (from before the last off) or `none`. Expected after each step: the `shown` line. `(withheld: it may hold a secret)` is the whole of a line that names or shows a credential.

## `server/pr-ages.json`: old and quiet open pull requests

Input: the time `at`, a repository's open `total` and the `read` pull requests, earliest created first, each with `created`, last commit `committed` and last `updated`. A pull request is `old` when more than 48 hours have passed since creation or the last commit, whichever is later, and `quiet` when more than 48 hours have passed since its last update. `more` says either count may be higher than found because some were not read. `since` is the earliest moment an old one is measured from, `""` if none.

## `collector/flags.json`: heavy context and idle sessions with open work

Input: the limits `contextTokens` and `idleSeconds` (0 is none; a message is late after 1800 s and the window fraction is 0.85), and a session read as `state` with `tokens` of a `window`, last active `idleFor` seconds ago, with `pending` messages, the oldest `mailAge` seconds old. Expected: the state `expect` and its `rule`; an `idle-owing` session has been so since the later of its last activity and its oldest pending message.

## `server/worktrees.json`: one path on several machines

Input: `reports`, each from the collector `device` on `host` with one worktree `tree` (identifier) at `path`. Expected: one worktree on the board for each report, each with its own identifier, its machine and its path, and the same identifier for a collector whether or not the others report.

## `collector/paths.json`: when worktree paths may be sent

Input: `steps` on one machine, in order: `on` or `off` as this release does it, `on-earlier` or `off-earlier` as a release before worktree paths did it. Expected after each step: whether scanning is on (`scan`) and whether `paths` are sent.

## `server/reader.json`: the read-only board key

`row`, `usage` and `mail` are every field a read-only key is given for a session, its usage and its message counts (`Name` is left out when empty). In `keys`, two enrollments of the kinds `first` and `second` use one public key and both start before either is approved: the first completes, the second is refused, and the key is stored once.

## `collector/processes.json`: the process table

Input: the listing of process `names` and the listing of `args`, each line a process number, parent, account and text, and the collection `account`. Expected: the processes in `want`, by number. A number whose parent or account differs between the listings keeps no arguments.

## `collector/agy.json`: what is read of a Google agy process

Each case has a `kind`. `model`: the process `args`; expected `want`, the value after `--model` (or joined by `=`), or empty when it is missing or is not a model name; the other arguments carry the seat's prompt and are not read. `log`: the `files` a process holds open; expected `wantHome` and `wantLog`, the latest `.gemini/antigravity-cli/log/cli-*.log` and the home it lies in, and nothing for any other file, the token file included. `account`: a `log` text; expected `want`, the address of its latest `applyAuthResult` line, or empty if it is not an address. `quota`: a `log` text and the `stamp` of its latest quota line; expected `wantAfterSeconds`, how long after that stamp the quota returns (`Resets in 3h 20m`, `5h`, `45m`), or 0 where the line gives no time. Cases marked `synthetic` follow a described log line, not a recorded one; the case named `recorded` is a line from a real agy log (hours, minutes and seconds, of which the seconds are not used).

## `collector/compare.json`: the board set against the census

Input: inventory `rows`; `seen`, the state and rule the collector's sweep gave each, by row ID; the census's `seats`; and `expected`, runners by name. Expected: the compared rows in `want`, in name order, and in `unmet` the expected names that are absent, of another runner or in disagreement.

## `collector/sweep.json`: the collector's pane listing

Input: a `listing` of `list-panes -a`, tab separated: pane, dead, first process, window activity, panes in the window, server, session, path. Expected: the `server` of the last line read and each pane by ID, listed once with every session that holds it; its screen is not yet read.

## `collector/panes.json`: one tmux socket's panes

Input: the `socket` name and its pane `listing`, tab separated: pane, dead, first process, session. Expected: the panes in `want`; any other line is dropped.

## `collector/census-report.json`: the census as printed

Input: the time `at`, the `sockets` read, each socket's pane `listings` (as text, or as `listingHex` where it is not UTF-8; each such byte prints as one U+FFFD, as Go 1.27 writes it), `tmuxProblem`, and the two process listings with the collection `account`. Expected: `want`, the whole output byte for byte. The sentences in `evidence` and `mail` are part of those bytes.

## `collector/census-cli.json`: the `census` command

Input: the command line `args` (`{dir}` is the test's temporary directory); the `sockets` of this account and other `files` in its tmux socket directory; for each socket what tmux does, and under `-a` and `-p` what it does when `--compare` lists and reads with no socket named (`listing` it prints, `stderr` and `exit` status, or `hangs`); `noTmux` where there is no tmux program; the two process listings `names` and `process` (`{uid}` is the account); `psFails` where `ps` fails; the files of the `home` folder (`{dir}` in them and in what is printed stands for that directory too); `starts` and `lsof`, what `ps` prints of when processes began and `lsof` of what they hold open, each under the list of process numbers it must be asked for, with `startsExit` and `lsofExit`, the statuses those end with (what was printed still counts). `darwin` marks a case that needs `lsof`, which Linux does not run. Expected: `want`, with the `exit` status, the `stdout` byte for byte (the time `at` is 0) and the `stderr`, or only its `stderrPrefix` where the rest is wording of the machine's own error. A usage mistake prints the usage line and exits 1; a census with a problem or no socket prints the report and then `the census is incomplete`, exit 1.

## `server/store-recovery.json`: a store that could not write

Input: the collectors `devices` (approved) and `steps`, each a revocation request (`revoke`: a device id) made while the server's data `disk` takes writes (`ok`) or refuses them (`full`). Expected: the HTTP `status` of each. Where a case gives `after`, the status each named device has once writes work again: a change a refused request made is gone, as after a restart. A request whose state write is refused answers 503 and the store then refuses every request with 503 as long as the write keeps failing; the first request after writes work again is served, with no restart. A request that writes nothing (an unknown id) is not refused by a store that never failed.

## `collector/outbox-retention.json`: what the collector keeps until the server has it

Input: the budget `limit` and kept `age` (`tiny`: less than any one observation, or shorter than the time the test takes; `ample`), `puts` observations written, and `acknowledged` (the server's acknowledged offset, default none). Expected: in `want`, the `first` offset still held, the number `held` in the next batch, the `dropped` count the batch reports, and whether the collector is `over` budget (it says so loudly). An observation the server has not acknowledged is never dropped, however old or large the outbox has grown, except the one the server refuses outright (a request it will never take), which is discarded and counted; only acknowledged ones leave. The age has no effect. `pressedPuts` are observations made while the disk is nearly full: they are refused (counted as `refused`), not stored, and what is queued stays; `putsAfter` are made once the backlog has been acknowledged and are stored. The collector goes on delivering while it cannot store.


## `collector/repo-harnesses.json`: whose a repository is

`worktree`: input a worktree's `path` and the session `rows`; expected the row the worktree is kept for: the folder after `work` or `worktrees` is its ID or name, with or without a suffix after a hyphen, and the longest match wins. `project`: input the repositories by owner and name, and the project an org chart names for a session; expected the one repository of that name, whatever the letters' case, or none when no repository or several have it. `worked`: input successive reports, each by a collector `device` (`null` clears or revokes that collector) with its repositories' `owners` and the `sessions` in their worktrees; expected for each repository on the board the names, those on it now first, then those any collector reported before. A name stays while its repository stays on the board and the collector that reported it is not cleared or revoked.

## `collector/repo-summary.json`: counting a repository

`counts`: input the local `branches` and the `base` they are compared with. Expected: the number of branches, those `merged` into the base and still there (the base's own branch not among them), `pushed`, `unpushed` and `uncounted`. `reachable`: input a `git rev-list --parents` listing of the commits on no remote branch, and `heads`; expected for each head how many listed commits it reaches. `chart`: input an org chart and the session `rows`; expected the rows with the folder the chart names, and a row marked `chartOnly` for each seat that has none.

## `server/sign-out-record.json`: "Sign out everywhere" as stored

Input: the owner `record` as `collectors.json` holds it, and a leftover `password` file as `owner-password.json` holds it. Expected: whether that password is `usable`, and the `PasswordEpoch` in the record after it is read and saved (`saved`, 0 when absent). The answer is the same after the record is read again. A release keeps both fields, `PasswordEpoch` and the file's `Epoch`, and their names, so that a rollback to it keeps the sign-out. A record that has lost the field, as a save by a release before 0.5.0 leaves it, takes the old password again.

## `collector/agy-live.json`: what an agy conversation and a status line say

Each case has a `kind`. `turn`: a `log` line of a conversation record; expected the model `want`, `wantEffort`, `wantTokens` (input plus cache read), empty and zero when the line is no reply, and `wantWindow`, the 500000 `agy` compacts near. `status`: a `log` holding the screen of harness `cli`; expected `want` and `wantEffort` from its status line. `shown`: as `status`, on a row that already has `model` and `effort`; expected what it then shows. Only the Rust port runs these: the Go program does not read `xhigh` or `max` from `agy`, nor give it a window.

## `collector/transcripts.json`: which transcript a harness process writes

Input: the `files` of a home folder by path with their contents, the symbolic `links` in it (path to target), one process (`cli`, `pid`, `began` in Unix seconds, null when its start could not be read) and the files it holds `open`. All paths are written from the home folder, a link's target too. Expected: the transcript's `path` and the `config` folder its harness is configured from, both `""` when none, the `started` time, and `unknown`, true when the lookup could not be made. Two records or two transcripts decide nothing, and a transcript must be a file of the account, no link, inside a store.

## `collector/shared.json`: a transcript two rows would show

Input: the `files` of a home folder, the symbolic `links` and `hard` links in it (path to target), the logs `configured` for rows, and the transcript `found` for each other row (`cli`, `path`), all paths from the home folder. Expected: the rows that keep their found transcript. It must be a file of the account, no link, in a store of its harness, and no other row's, told by the file and not by the path; a configured log keeps its file.

## `server/passkey.json`: checking a passkey answer

The checks of WebAuthn that need no key. `client`: whether the browser's `json` answers this `challenge` (unpadded base64url) for a `kind` (`registration` or `assertion`) from one of the `origins`, and not from a frame of another page. `authenticator`: for the authenticator data `hex`, the signature counter to keep, or null when refused: it must be for `rp_id`, with the user present and verified, and a counter that either side counts must have risen; and the data must be framed exactly (at registration a credential id of 1 to 1023 bytes and one CBOR map for its key, then one map of extensions if flagged, and nothing after). These checks own the framing, not what the key says. A byte order mark before `json` is dropped. `challenges`: a challenge is taken once, within 300 seconds, for what it was issued for. Passing these proves nothing by itself: the signature is checked apart.

## `server/release-manifest.json`: what a release is made of

`manifests`: the text of a `MANIFEST.json`; expected what is read from it, or null when it is refused. It has exactly `schema` (`zeo.release-manifest/v1`), `product` (`harnessdoctor`), `version` (three numbers, no `v`), `commit` (40 lower-case hex), `released_at` (UTC) and `artifacts`: exactly `server` and the three collectors, each exactly `file` (the name that version and platform have), `sha256` and `sig_file` (`file` and `.sig`). `files`: whether `content` is the file with that `sha256`. Neither says who wrote the manifest: its signature is checked apart, before it is read.

## `server/github-app.json`: GitHub through a GitHub App

The server runs one program for GitHub (`ghPath`). A program that stands in for `gh` there, signing in as a GitHub App, answers:

- `commands`: `args` as the server passes them. `version` prints a line and exits 0; `query` posts `body` to GitHub's GraphQL API as the installation of `owner`; anything else is `refused`: the document must be one of the server's two reads, word for word but for the branch names asked about, with that read's variables, and the owner and repository plain names.
- `claims`: the signing input of the App's RS256 token for an `app` at `now`: issued 60 seconds before, expiring 540 after.
- `installations`: the id, in GitHub's list of the App's installations, that reads `owner`; null when none does.
- `tokens`: the token in GitHub's answer to asking for one; null when there is none to use.
- `answers`: GitHub's `status`, its `x-ratelimit-remaining` and `body`; expected the `exit` status, whether the body goes to standard output, and what standard error `says`, which the server reads: `rate-limit`, `sign-in`, `not-found` or `unavailable`, `""` for nothing.

## `collector/process-facts.json`: what is read of a process

`starts`: the `listing` of `ps -o pid=,lstart=` under `LC_ALL=C` and `TZ=UTC0`; expected, by pid, when each process began in Unix seconds. A line that does not read is passed over. `open`: the `listing` of `lsof -Fpn`; expected, by pid, the paths each holds open.

## `collector/census-facts.json`: what each harness process is running

Input: the `files` of a home folder, the harness `processes` (`cli`, `pid`, `args`, `began` in Unix seconds or null, the files held `open`) and whether `emails` were asked for. Expected, by pid: the `facts` the census adds, as it prints them. `"unknown"` is what could not be read. A transcript or an `agy` log that two processes hold describes neither.

## `collector/observed.json`: one look of the collector

Input: screen `rules`; per case the inventory `rows`, what a fake tmux answers (`listing`, `stderr`, `exit`, `screens` by pane) and the `processes`, which cannot be read where `noProcesses` is set. Expected: each row's `state`, `rule`, `pane` and screen `hash`, empty where there is none; `problem` and `captureDetail`; and in `calls` what tmux was asked, so that the screen read is that of the pane the row has moved to.

## `collector/inventory.json`: the rows a sweep takes

Input: the text of an `inventory`. Expected: `refused` where it does not load, else in `want` the rows to sweep, registered before discovered: discovered rows only while discovery is on and following is off, and with following off neither the rows it added nor the names it set.

## `collector/discovery-run.json`: one look for discovery

Input: per case the inventory `rows`, what a fake tmux answers (`listing`, `stderr`, `exit`) and the `processes`, which cannot be read where `noProcesses` is set. Expected: `failed` where nothing is learned, else the rows to `keep` and the `passing` ones; and in `calls` what tmux was asked.

## `collector/rewrite-refused.json`: inventories no writer touches

Each inventory loads but gives a name twice, in any case. Registering a session, following tmux and remembering where a session is now all refuse it and leave the text as it is, as recording discovered rows does.

## `collector/add-rows.json`: recording discovered rows

Input: the text of an `inventory`, the rows discovery would `keep` and the `stale` ones whose pane number a kept row now has. Expected: `refused` where it does not load, else in `want` the new text of the inventory, byte for byte, or null where it gains nothing.

## `collector/edit-inventory.json`: replacing an inventory

Input: the file's `path` below an empty directory, its text in `inventory` (null where there is none) and its `mode`, and what the edit returns: `next`, null for no change, or a failure where `fails` is set. Expected: in `want` the file afterwards, byte for byte, or null where none is written, and its permissions in `wantMode`. No temporary file is left.

## `collector/compare-run.json`: the sweep of a comparison

Input: per case the text of an `inventory`, what a fake tmux answers (`listing`, `stderr`, `exit`, `screens` by pane), the `processes`, which cannot be read where `noProcesses` is set, and the census's `seats`; the shipped rules. Expected: `failed` where there is no conclusion, else the compared rows in `want`; and in `calls` what tmux was asked.
