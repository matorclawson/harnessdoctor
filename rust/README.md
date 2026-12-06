# The Rust engine

Harnessdoctor is being ported from Go to Rust a row at a time. A row first states its behaviour as cases in
`contracts/v1`, which both implementations run, then ports it byte for byte. The Go program is what ships: a process
type moves to Rust only when all of its rows pass, and the Go one stays available to go back to.

| Row | Crate | Ported | Not yet |
| --- | --- | --- | --- |
| 1 | `harnessdoctor-census` | reading the two process listings and a tmux pane listing, naming mail listeners, sorting a machine's census and printing it | the command, its arguments and exit status, running `ps` and tmux, what each session runs (`facts`, `--emails`), `--compare` |
| 3 | `harnessdoctor-census`, `usage` | what one line of a Claude Code or Codex transcript says of a turn: its tokens, window, time, latency, model, reasoning level and harness version, with the JSON and RFC 3339 rules of Go that decide which lines count | finding and opening transcripts, reading a file's tail, following one across restarts |
| 4 | `harnessdoctor-census`, `starts` | the start time of each process in a `ps -o pid=,lstart=` listing, read as Go's `time.Parse` reads `Mon Jan 2 15:04:05 2006` | running `ps`, matching starts to transcripts |
| 5 | `harnessdoctor-census`, `claude_session` | whether a decoded Claude session record belongs to the observed process | opening session records, finding transcript files and resolving ambiguous matches |

Expected output is what a Go 1.27 build prints.

`make rust` checks format and lints and runs the cases. It needs Rust 1.97 or later and no outside crates.
