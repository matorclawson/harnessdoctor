# The Rust engine

Harnessdoctor is being ported from Go to Rust a row at a time. A row first states its behaviour as cases in
`contracts/v1`, which both implementations run, then ports it byte for byte. The Go program is what ships: a process
type moves to Rust only when all of its rows pass, and the Go one stays available to go back to.

| Row | Crate | Ported | Not yet |
| --- | --- | --- | --- |
| 1 | `harnessdoctor-census` | reading the two process listings and a tmux pane listing, naming mail listeners, sorting a machine's census and printing it | the command, its arguments and exit status, running `ps` and tmux, what each session runs (`facts`, `--emails`), `--compare` |
| 5 | `harnessdoctor-census`, `derive` | the state, rule, activity, time in state and repeat count of a row from what was read of its screen, transcript and mail, in Go's order of rules and with its wrapping arithmetic | reading the screen, transcript and mail, the alerts the states raise |
| 7 | `harnessdoctor-census`, `holds` | what is kept while a session cannot be read, so that its time in state does not start again, and that last activity does not go back (`times.json`, run with `derive`) | the file that keeps it across a restart, and its write failures |

Expected output is what a Go 1.27 build prints.

`make rust` checks format and lints and runs the cases. It needs Rust 1.97 or later and no outside crates.
