# The Rust engine

Harnessdoctor is being ported from Go to Rust a row at a time. A row first states its behaviour as cases in
`contracts/v1`, which both implementations run, then ports it byte for byte. The Go program is what ships: a process
type moves to Rust only when all of its rows pass, and the Go one stays available to go back to.

| Row | Crate | Ported | Not yet |
| --- | --- | --- | --- |
| 1 | `harnessdoctor-census` | reading the two process listings and a tmux pane listing, naming mail listeners, sorting a machine's census and printing it | what each session runs (`facts`, `--emails`), `--compare` |
| 2 | `harnessdoctor-census` | the command: its arguments and exit status, finding this account's tmux sockets, running `ps` and tmux (1 s each, 30 s in all), the incomplete notice (`harnessdoctor-census` binary) | `--emails`, `--compare` |
| 3 | `harnessdoctor-census` | what a session runs, from its transcript lines (`session_facts`) | reading the files around it |
| 4 | `harnessdoctor-census` | the activity line: cleaning text, what a transcript entry says, reading a transcript from its end (`activity`), with its own small regex matcher | the consent steps, which are the server's (`consent` cases) |
| 5 | `harnessdoctor-census` | what a transcript line says of context and turns: tokens, window, latency, model, level, version (`parse_usage`; `session_facts` now runs on it) | reading the transcript files and finding them |
| 6 | `harnessdoctor-census` | following a transcript by offset: whole lines, the 4 MiB sweep, long lines passed over, the Codex start version (`tail`) | finding which transcript a process runs |
| 7 | `harnessdoctor-census` | which transcript belongs to a process, from the files alone: Claude Code session records, Codex rollouts held open, and opening a found transcript only while it lies in a store (`logs`; cases in `contracts/v1/collector/logs.json`) | the process, pane and `lsof` lookups that feed it (`findLogs`) |
| 8 | `harnessdoctor-census` | which transcript each row of a machine shows (`find`): the runner of a row, held-open rollouts, Claude Code records, agy logs, files two rows would share; which pane holds a row's session (`locate`) what the process table adds to a sweep (`judge`, `settle`, quiet sessions), reading a tmux sweep (`parse_sweep`), a closed session and whether the table is needed | rememberPlaces (a file write) and the tmux calls |

Supported home paths (row 7): Go builds the patterns that find further Claude Code and Codex folders from the home path, so a home that holds `*`, `?`, `[` or `\` is read as a pattern there. The Rust crate does not copy that: for such a home it searches no folders by pattern and finds only the usual `.claude` and `.codex` ones. A home without those characters, which is every ordinary one, behaves as in Go.

Expected output is what a Go 1.27 build prints.

Where the Rust command differs from Go on purpose: it asks `/usr/bin/id` or `/bin/id` for the real user id (Go reads it itself), so a machine with `id` at neither exits 1 without a report; and it gives up on a program whose child still holds its output open at the deadline, where Go waits for it.
| 3 | `harnessdoctor-census` | what a session runs from its transcript lines (`session_facts`) | the file reading around it |
| 4 | `harnessdoctor-census` | the activity line: cleaning text, what a transcript entry says, reading a transcript from its end (`activity`) | the consent steps, which are the server's (`consent` cases) |

`make rust` checks format and lints and runs the cases. It needs Rust 1.97 or later and no outside crates.
