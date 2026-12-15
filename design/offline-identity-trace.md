# Offline identity: entry-point trace

This is an investigation at product commit `9272ae1`, not an implemented
format or a release decision.

The collector's discovery maps a detected runner to the exact tmux session
name (`discover.go`, `unregistered`), using the process tree and
`censusCLI` for Codex, Claude Code and agy. It also makes transient `none`
targets for listeners with no detected runner. A `none` target therefore is
not, by itself, proof that a seat never had a harness. A hand-registered
target can have a stable ID different from its session name (`sessionName`),
so replay must retain that row's identity rather than blindly create another
row named for the session.

The sweep marks both target ID and session name active before `collect`, then
calls `listOffline` for names without an active target or tmux session.
`collect` applies a close record to configured rows; `listOffline` uses only
the prior local observation's CLI and substitutes `none` on a miss. The
bounded shutdown log supplies only name, time and reason. Thus a fresh outbox
cannot reconstruct the harness. Activity after the close prevents applying
the record, but activity alone is not a complete ordering of harness changes.

On this host the active architect-nudge v31 script has two distinct paths:
`go_offline` captures the pane, kills the session, then appends SHUT-DOWN.txt
and a schema-1 JSON record; the approved-shutdown loop kills the session and
appends only SHUT-DOWN.txt. Neither records a pre-kill runner. Both need to
participate in any writer contract. The script and its launch configuration
are separately owned; this trace changes neither.

The contract must bind evidence to the exact host, tmux server and session,
distinguish a proven helper from missing or ambiguous evidence, and order the
evidence against later runner observations and subsequent closures. Capture
must precede termination and failed or ambiguous capture must remain unknown.
Do not promote a prior offline label into a live detection. A timestamp alone
at second resolution cannot resolve a same-second restart or harness switch;
ordering and atomicity across writer and collector remain design questions.
Legacy records need an explicit unknown representation. The existing bounded
tail also means that retention and cold replay cannot be assumed durable just
because a new field is appended to that log.

Required regressions include both writer paths, failed/ambiguous capture,
same-seat restart and switch, different stable ID, old and reordered records,
legacy unknown versus proven helper, and fresh-outbox replay through the
collector and board for each supported harness. The two historical seats must
be reconciled only from independently verified exact-seat evidence.
