# Contracts, version 1

Behaviour every implementation must show, as data. A case never depends on message text: states and rules are closed codes.

## `collector/places.json`: where a session is

Input: inventory `rows` (as stored), the tmux `server` identity and its `panes`. Expected, for each row `id`: the `pane` it is in, or a `rule` saying why none. A row with `rule` `""` was found.

## `collector/times.json`: activity and time in state

Input: successive observations of one session. `activity` is tmux's time of the last output, 0 if unknown. `restart` means the collector is restarted before that step. `lost` means the observation of that step was not stored. Expected after each step: `since` and `activity`.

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

## `collector/mail.json`: mail counts

Input: an `answer` of the mail-counts command, the time `at` and the `stale` limit in seconds. An answer needs its own time, a time for pending mail and none without it, and each mailbox once. Expected: `rejected`, or the counts by mailbox in `seats`, and in `want` the state of an idle row of each name. A mailbox that is not listed is unknown, not empty.

## `collector/facts.json`: what a session runs

Input: the harness `cli`, transcript `lines`, and in `held` a model already noted by a release that recorded no time for it. Expected: the `model`, reasoning level `effort` and harness `version` of the latest turn, `""` where unknown, the time `at` of the record naming them, the time `since` which that model and level have run unbroken, and `open` where they may have run before it. A subagent's turns are not the session's.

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

## `collector/panes.json`: one tmux socket's panes

Input: the `socket` name and its pane `listing`, tab separated: pane, dead, first process, session. Expected: the panes in `want`; any other line is dropped.

## `collector/census-report.json`: the census as printed

Input: the time `at`, the `sockets` read, each socket's pane `listings` (as text, or as `listingHex` where it is not UTF-8; each such byte prints as one U+FFFD, as Go 1.27 writes it), `tmuxProblem`, and the two process listings with the collection `account`. Expected: `want`, the whole output byte for byte. The sentences in `evidence` and `mail` are part of those bytes.

## `server/store-recovery.json`: a store that could not write

Input: the collectors `devices` (approved) and `steps`, each a revocation request (`revoke`: a device id) made while the server's data `disk` takes writes (`ok`) or refuses them (`full`). Expected: the HTTP `status` of each. Where a case gives `after`, the status each named device has once writes work again: a change a refused request made is gone, as after a restart. A request whose state write is refused answers 503 and the store then refuses every request with 503 as long as the write keeps failing; the first request after writes work again is served, with no restart. A request that writes nothing (an unknown id) is not refused by a store that never failed.

## `collector/outbox-retention.json`: what the collector keeps until the server has it

Input: the budget `limit` and kept `age` (`tiny`: less than any one observation, or shorter than the time the test takes; `ample`), `puts` observations written, and `acknowledged` (the server's acknowledged offset, default none). Expected: in `want`, the `first` offset still held, the number `held` in the next batch, the `dropped` count the batch reports, and whether the collector is `over` budget (it says so loudly). An observation the server has not acknowledged is never dropped, however old or large the outbox has grown, except the one the server refuses outright (a request it will never take), which is discarded and counted; only acknowledged ones leave. The age has no effect. `pressedPuts` are observations made while the disk is nearly full: they are refused (counted as `refused`), not stored, and what is queued stays; `putsAfter` are made once the backlog has been acknowledged and are stored. The collector goes on delivering while it cannot store.


## `collector/repo-harnesses.json`: whose a repository is

`worktree`: input a worktree's `path` and the session `rows`; expected the row the worktree is kept for: the folder after `work` or `worktrees` is its ID or name, with or without a suffix after a hyphen, and the longest match wins. `project`: input the repositories by owner and name, and the project an org chart names for a session; expected the one repository of that name, whatever the letters' case, or none when no repository or several have it. `worked`: input successive reports, each by a collector `device` (`null` clears or revokes that collector) with its repositories' `owners` and the `sessions` in their worktrees; expected for each repository on the board the names, those on it now first, then those any collector reported before. A name stays while its repository stays on the board and the collector that reported it is not cleared or revoked.

## `collector/repo-summary.json`: counting a repository

`counts`: input the local `branches` and the `base` they are compared with. Expected: the number of branches, those `merged` into the base and still there (the base's own branch not among them), `pushed`, `unpushed` and `uncounted`. `reachable`: input a `git rev-list --parents` listing of the commits on no remote branch, and `heads`; expected for each head how many listed commits it reaches. `chart`: input an org chart and the session `rows`; expected the rows with the folder the chart names, and a row marked `chartOnly` for each seat that has none.

## `server/github-token.json`: where the GitHub token of an owner comes from

Input: an `owner` (its `name`, and where its token comes from: a `tokenFile`, or `openpassword`), the `command` that fetches the token (its `exit` code, `stdout` and `stderr`, or `hang`), the time `now`, and what the server already holds (`cached`, `last_good`). Expected: a closed `state` for each owner: `ok`, `token-file`, `config-both-sources`, `not-granted` (exit 10), `revoked` (11), `installation-missing` (12), `broker-updating` (13, with `wait_seconds` from `retry-after N`, else 60), `broker-unreachable` (14), `malformed` (15, or exit 0 with anything but exactly one line `{"token", "expires_at"}` holding a token of 1 to 4096 bytes without whitespace and a future time), `command-failed` (1, 2 or any other exit), `timeout`, and, after the token was used, `github-refused` and `scope-missing`.

A good token is held in memory only, until five minutes before `expires_at`, and goes to gh's environment and nowhere else: not to a log, a page, an API answer, the inventory, a command line or a disk (`token_absent_from`). The command runs from `/`, with no shell and a clean environment that lacks `GH_TOKEN` and `GITHUB_TOKEN`. When no token is had there is no fallback to gh's own sign-in or to a token in the environment, and gh is not run. A failure keeps the last good figures with their age and never shows them as current or as a dash; with none, the GitHub columns are left out. Each owner has its own state. The command's own output is never repeated in a failure line.
