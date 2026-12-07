# The Rust engine

Harnessdoctor is being ported from Go to Rust a row at a time. A row first states its behaviour as cases in
`contracts/v1`, which both implementations run, then ports it byte for byte. The Go program is what ships: a process
type moves to Rust only when all of its rows pass, and the Go one stays available to go back to.

| Row | Crate | Ported | Not yet |
| --- | --- | --- | --- |
| 1 | `harnessdoctor-census` | reading the two process listings and a tmux pane listing, naming mail listeners, sorting a machine's census and printing it | the command, its arguments and exit status, running `ps` and tmux, what each session runs (`facts`, `--emails`), `--compare` |
| 6a | `harnessdoctor-census`, `places` | the pane, or the reason for none, of each hand-registered row of a tmux sweep, by session name, with renames, restarted servers and rows that share a pane | judging a sweep against the process table, the observation of a row |
| 6b | `harnessdoctor-census`, `sample` | judging a sweep against the process table (mail listeners, runs started by a listener, harnesses that moved to another pane or exited, a table that could not be read) and the state a row gets from it | reading tmux, capturing screens, comparing the board with the census |
| 6c | `harnessdoctor-census`, `compare` | matching the board's observation of each row to the census by session name, and which board states can be true of which census runner | the command that runs both and prints them, the seats someone expected |

Expected output is what a Go 1.27 build prints.

`make rust` checks format and lints and runs the cases. It needs Rust 1.97 or later and no outside crates.
