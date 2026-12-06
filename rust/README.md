# The Rust engine

Harnessdoctor is being ported from Go to Rust a row at a time. A row first states its behaviour as cases in
`contracts/v1`, which both implementations run, then ports it byte for byte. The Go program is what ships: a process
type moves to Rust only when all of its rows pass, and the Go one stays available to go back to.

| Row | Crate | Ported | Not yet |
| --- | --- | --- | --- |
| 1 | `harnessdoctor-census` | reading the two process listings and a tmux pane listing, naming mail listeners, sorting a machine's census and printing it | what each session runs (`facts`, `--emails`), `--compare` |
| 2 | `harnessdoctor-census` | the command: its arguments and exit status, finding this account's tmux sockets, running `ps` and tmux (1 s each, 30 s in all), the incomplete notice (`harnessdoctor-census` binary) | `--emails`, `--compare` |

Expected output is what a Go 1.27 build prints.

`make rust` checks format and lints and runs the cases. It needs Rust 1.97 or later and no outside crates.
