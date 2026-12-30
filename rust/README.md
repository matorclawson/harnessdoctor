# The Rust engine

Harnessdoctor is being ported from Go to Rust a row at a time. A row first states its behaviour as cases in
`contracts/v1`, which both implementations run, then ports it byte for byte. The Go program is what ships: a process
type moves to Rust only when all of its rows pass, and the Go one stays available to go back to.

| Row | Crate | Ported | Not yet |
| --- | --- | --- | --- |
| 1 | `harnessdoctor-census` | reading the two process listings and a tmux pane listing, naming mail listeners, sorting a machine's census and printing it | |
| 2 | `harnessdoctor-census` | the command: its arguments and exit status, finding this account's tmux sockets, running `ps` and tmux (1 s each, 30 s in all), the incomplete notice (`harnessdoctor-census` binary) | |
| 3 | `harnessdoctor-census` | what a session runs, from its transcript lines (`session_facts`) | reading the files around it |
| 4 | `harnessdoctor-census` | the activity line: cleaning text, what a transcript entry says, reading a transcript from its end (`activity`), with its own small regex matcher | the consent steps, which are the server's (`consent` cases) |
| 5 | `harnessdoctor-census` | what a transcript line says of context and turns: tokens, window, latency, model, level, version (`parse_usage`; `session_facts` now runs on it) | reading the transcript files and finding them |
| 6 | `harnessdoctor-census` | following a transcript by offset: whole lines, the 4 MiB sweep, long lines passed over, the Codex start version (`tail`) | listing processes to find their transcripts (row 19 names them) |
| 7 | `harnessdoctor-census` | what a screen says by the rules file (`screen::classify`, `screen-rules` cases) and its hash (`screen::hash`), with the matcher extended to what `config/rules.json` uses | reading the rules file (row 8), capturing the screen |
| 8 | `harnessdoctor-census` | reading a rules file (`screen::load`, `rules-file` cases), with its own JSON reader, and from disk within a size limit (`screen::load_file`) | choosing which file, capturing the screen |
| 9 | `harnessdoctor-census` | which pane each inventory row is in (`places::locate`, `places` cases) | |
| 10 | `harnessdoctor-census` | what a row shows while its transcript cannot be looked up (`lookup`, `lookup` cases) | the lookup itself and reading what it finds |
| 11 | `harnessdoctor-census` | reading a mail-counts answer (`mail::parse`, the parsing part of the `mail` cases) | |
| 12 | `harnessdoctor-census` | what is flagged on a session that was read: unanswered mail and a heavy context (`flags::flag`; `flags` cases and the states in `mail` cases) | the collector that supplies what it judges |
| 13 | `harnessdoctor-census` | a reading set against the one before: last activity, time in state, loops, and times held through failed readings (`times::derive`, `times::Holds`; `times` cases); reading and writing the file that keeps the held times across a restart, byte for byte as Go does (`held::{load,save}`, `held` cases) | nothing loads or saves it in a running collector yet |
| 14 | `harnessdoctor-census` | which rows move to where their sessions were found (`records::moves`, `records` cases) and the rule of a screen that could not be captured (`captures` cases) | writing the inventory file, and capturing |
| 15 | `harnessdoctor-census` | keeping an inventory in step with its tmux server (`follow::follow`, `follow` cases) and naming an added row (`follow::followed_id`) | reading and writing the file, listing tmux |
| 16 | `harnessdoctor-census` | what a sweep and the process table say of each row, moving it to where its harness runs (`liveness::judge`, `liveness` cases) | listing tmux, reading the table and the screens |
| 17 | `harnessdoctor-census` | what an `agy` process shows: its model, which log it holds open, and the account and quota in that log, read from a regular file the account owns, and what the row then shows, where figures are only those of a process whose start was known (`agy::{model,log,contents,read,fill}`, `agy` cases); its conversation record (`agy::{conversation,turn}`) and what an `agy` or Codex status line shows (`status::{model,show}`), with `xhigh`, `max` and a 500000 window that Go does not read (`agy-live` cases) | the zone itself (row 18); passing it to `agy::read` is the collector's |
| 18 | `harnessdoctor-census` | the local time zone, from `TZ` or `/etc/localtime`: what Unix time a time written without a zone is, with a skipped or repeated hour settled as Go settles it, and the local year of a moment (`zone::Zone`, `zone` cases). Leap seconds are passed over, as in Go | finding the zone in Go's own embedded copy, on a machine with no zone files |
| 19 | `harnessdoctor-census` | which transcript a Claude Code or Codex process writes, from the session record and the files held open (`transcripts::of`, `transcripts` cases); stricter than Go about a session record | running `ps` and `lsof` (row 21 reads their listings) |
| 20 | `harnessdoctor-census` | opening a found transcript again only as the file in a store, and dropping one that two rows would show (`transcripts::{open,unshared}`, `shared` cases) | the deadline on a file system that does not answer |
| 21 | `harnessdoctor-census` | reading the `ps` listing of when processes began and the `lsof` listing of what they hold open (`processes::{starts,open_files}`, `process-facts` cases); a fraction of a second is refused | running the commands, and `/proc` on Linux |
| 22 | `harnessdoctor-census` | what each harness process is running, from its transcript or `agy` log and its settings file (`running::facts`, `census-facts` cases); stricter than Go about a settings file | |
| 23 | `harnessdoctor-census` | what each session runs in the command's report, and `--emails`: running `ps` and `lsof`, or reading `/proc` on Linux (`census-cli` cases); nothing is used from a command that did not answer in time, and with no `HOME` no record is read | `--compare` |
| 24 | `harnessdoctor-census` | how the collector's reading of each row is judged against the census (`compare::{compare,unexpected}`, `compare` cases) | |
| 25 | `harnessdoctor-census` | reading the sweep's pane listing (`sweep::parse`, `sweep` cases); a byte that is not UTF-8 is replaced | |
| 26 | `harnessdoctor-census` | the sweep's tmux calls: listing every pane, reading the screens of the panes rows are in, in command sequences, one by one where a sequence fails, each within a second (`capture::take`, `sweep-run` cases) | |
| 27 | `harnessdoctor-census` | one look of the collector: placing rows, judging them against the process table, and reading the screens of the panes they are then in (`observe::observe`, `observed` cases); the process table is read at every look with rows that lists tmux or finds no server, more often than Go reads it | reading the inventory, the rules file and the process table for it (row 32 does, for `--compare`) |
| 28 | `harnessdoctor-census` | the rows a sweep takes from an inventory: what `parseInventory` accepts less what `consented` withholds (`inventory::read`, `inventory` cases); settings the sweep does not use are not checked, and a name given twice, a byte that is not UTF-8 or an unpaired surrogate is refused | reading the file, looking for further rows, and the rules file and process table (rows 30 to 32) |
| 29 | `harnessdoctor-census` | the rows discovery finds that an inventory lacks: sessions with a harness, and seats with only their mail listener (`discovery::unregistered`, `discovery` cases); a listener's seat that is not UTF-8 is not listed | recording the rows |
| 30 | `harnessdoctor-census` | one look for discovery: tmux listed, the process table read, and what the inventory lacks found (`discovery::look`, `discovery-run` cases); nothing is learned from a tmux that cannot be read | asking it of an inventory that has discovery on, and recording the rows |
| 31 | `harnessdoctor-census` | the sweep of a comparison: the rows of an inventory, those discovery finds, looked at and set against the census (`compare::sweep`, `compare-run` cases, with `inventory::load`); no conclusion without a process table, where Go goes on if no row needs it | |
| 32 | `harnessdoctor-census` | `--compare` in the command: the sweep at the collector's tmux socket, its report, `--expect` and the exit status (`census-cli` cases) | |
| 33 | `harnessdoctor-census` | what each row's transcript says in `--compare`, and `--show-logs`: the one harness found for a row, its transcript, dropped where another row would show it, and read from its end (`logs::figures`, `inventory::logs`, `census-cli` cases); what an `agy` log says is not read, as a comparison shows none of it | the deadline on a file system that does not answer |
| 34 | `harnessdoctor-census` | asking for the mail counts and keeping the answer: the client run at most once a minute with 3 s to answer, an answer kept for three minutes, a refusal ending it, and another mailbox or client starting over (`mail::Counter`, `mail-counter` cases); nothing runs it yet | the counts from a `mailUrl`, and passing them to the rows |
| 35 | `harnessdoctor-census` | writing discovered rows into an inventory's text, byte for byte as Go does but for how a string was escaped: a stale row gives up its pane number, and every other setting is kept (`record::add_rows`, `add-rows` cases); nothing writes the file yet | locking and replacing the file, and asking discovery of an inventory that has it on |

`harnessdoctor-state` is not a row of the port: it is new behaviour that only Rust has. It decides from a pane's screen
and processes whether a session is at work, asking, stopped or idle, never idle from a prompt alone, and why an idle
one is idle from the end of its last reply. It marks a harness's own processes by
what they run, so that a waiting session with them can read idle; a tool server or Codex's code-mode host is not one. Nothing runs it yet: there is no Rust collector or receiver around it.

`harnessdoctor-passkey` is new behaviour too: the checks of a passkey answer that need no key (`server/passkey` cases). It checks no signature, and no sign-in uses it.

`harnessdoctor-release` is new behaviour too: it reads a release's `MANIFEST.json` and checks a file against it (`server/release-manifest` cases). It checks no signature, builds no program, and nothing installs by it: the upgrade job checks the signature and reads the manifest itself, in shell (`upgrade-apply.sh`).

`harnessdoctor-github` is new behaviour too: what a program in the server's `ghPath` slot does when it signs in as a GitHub App (`server/github-app` cases). It has no signing and no HTTPS yet, and builds no program.

Expected output is what a Go 1.27 build prints.

Where the Rust command differs from Go on purpose: it asks `/usr/bin/id` or `/bin/id` for the real user id (Go reads it itself), so a machine with `id` at neither exits 1 without a report; and it gives up on a program whose child still holds its output open at the deadline, where Go waits for it.

`make rust` checks format and lints and runs the cases. It needs Rust 1.97 or later and no outside crates.
