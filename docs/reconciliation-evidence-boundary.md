# Confirmed session reconciliation: evidence boundary

Status: design for review. The helpers are unwired and no live inventory or
server rows have been changed. This does not authorize a reconciliation.

The operator-confirmed examples map two old registrations to current panes;
that authority is limited to those exact mappings and is not a rule that names
ending in `-new` are duplicates. Existing inventory history, a session name,
or a matching mailbox name cannot establish a runner incarnation. A grouped
session or two live panes can legitimately produce distinct observations.

## Trust in the listing

The current `tmux` helper launches an executable named `tmux` through `PATH`;
`tmuxSocket` supplies `-S` only when configured. The `pid.start_time` tuple in
`sweepFormat` is reported by the server in the listing itself. A canonical
string and consistent rows are useful validation, but cannot authenticate the
executable, socket or server. A successful subprocess exit cannot prove that a
listing is complete if an untrusted executable or server can fabricate it.
`reconciliationPaneSnapshot` rejects several malformed forms, and
`matchesConfirmedPane` checks one snapshot's shape; neither establishes these
trust properties or a stable observation.

Socket selection also depends on the entry point and inherited environment.
Pairing (`setup.go`) and `collector start` (`collectorstart.go`) use the
explicit socket when supplied; otherwise they take the first component of
`TMUX`. `startService` passes a nonempty value as `--tmux-socket`, but an
existing service definition may be preserved, so the requested start options
alone do not prove the active service's arguments. `collectorCommand` sets
`tmuxSocket` from its flag; `tmux` in `collect.go` adds `-S` only for a
nonempty value and inherits the rest of the environment. With no explicit
socket the tmux client makes its own selection, including any effect of its
inherited `TMUX` and `TMUX_TMPDIR` and its defaults. Census independently
enumerates sockets using `TMUX_TMPDIR` or its default. Do not assume these
entry points, a shell and a background service select the same server.

Record the actual long-running process arguments and relevant socket-selection
environment under the deployment's authorized inspection method, plus the
running service definition and selected socket identity. Check explicit,
inherited, unset and conflicting values; a changed environment, preserved old
service definition or fallback to a different default invalidates the result.
The `TMUX` value is input to selection, not authentication of its socket. This
is a source-level checklist, not an observation of the deployed service.

### Mini observation, 13 December 2026

The running launchd job reported PID 92802, account `rodbot`, an explicit
inventory path and no `--tmux-socket` argument. Its reported environment had
no `TMUX` or `TMUX_TMPDIR`, and its PATH began with
`~/.local/share/harnessdoctor/zeo2/bin`. At inspection that directory's `tmux`
was a shell wrapper executing `/opt/homebrew/bin/tmux -L zeo2 "$@"`.
Separately, `tmux -L zeo2` reported server PID 2000, start time 1796131750
and socket `/private/tmp/tmux-501/zeo2`; its listing showed the two confirmed
session names at panes `%602` and `%606`. The process table identified PID
2000 as a `tmux -L zeo2` server under the same account.

These are point-in-time readbacks, not proof of the running collector's actual
inherited environment, wrapper contents at every invocation, complete listing,
or socket and executable custody. In particular the wrapper is a separate
substitution surface, and a launchd definition is not a continuous process
attestation. The observation does not satisfy the mutation prerequisites below.

Before any mutation, a deployment-specific authority must identify the actual
collector account, tmux executable and socket, protect their paths and parent
directories from substitution for the entire operation, and bind the connected
server to a verified process incarnation. The exact method and platform support
are unresolved. Merely checking a path, PID or the self-reported tuple once is
not a fence. The server's termination, socket replacement, failed or truncated
listing and loss of trust must abort. Evidence must cover the real collector
socket and account rather than a separate test server.

## Direct runner and commit

The two reported current pane processes are direct Codex children of tmux;
the existing discovery candidate requires the mail listener to be an ancestor
of the runner and thus does not cover this topology. A unique mailbox listener
and a pane with the same text name are not by themselves proof that the two
belong to the same runner. A reviewed, authorized source must bind the specific
mapping and current process generation without relying on suffixes or name
reuse. Process watches detect events; they do not prevent them.

The inventory lock serializes only cooperating writers using the same lock
inode. Holding watches and checking just before rename leaves a race before the
rename; checking afterward can find a change after an irreversible visible
write. A correct protocol must explain its commit point, what prevents or
safely resolves such a race, how failed or crashed attempts recover, and how
old binaries and path replacement are fenced. If those properties cannot be
established, do not mutate. Retirement of the duplicate's already published
server observation and the canonical row's subsequent fresh observation need
separately ordered, durable handling; editing inventory alone does not verify
the board or erase already delivered events.

### Retirement path to verify

In the current collector sweep, the active set includes every configured ID
and its session name. After collecting targets and offline rows, the normal
removal loop queues a retirement for an ID in `q.last` that is not active,
provided the sweep was saved and either discovery is disabled or discovery has
looked. Capacity refusal has a
separate guarded retirement path. Removing an inventory row is not itself a
server retirement: admission, delivery, acknowledgement, restart and the
collector's actual deployed version all matter.

`listOffline` may create an offline row for a closure-log name absent from the
active set and tmux sample. A retired row is no longer stored, so the function
cannot distinguish it from a never-seen name. Before retiring a duplicate,
check whether its ID can appear in that log or be rediscovered; a later sweep
could recreate a row. Test the sequence including restart, delayed delivery and
a fresh canonical observation, and verify the server page. This source trace
does not prove the running binary's behavior or a complete retirement protocol.

Review must include executable/socket/server substitution, incomplete listings,
server restart, pane replacement and name reuse, grouped panes, same-binary
exec, mutation concurrent with validation and rename, crash and retry, delayed
retirement versus new observations, and readback on the signed-in live page.

### Retirement and revival candidate

The `fab2c52` regression places the closure line before the retirement: after
outbox reopen and delivery of the retirement, `listOffline` still recreates the
ID. Suppressing all future records by name would hide a legitimate later seat
with the same name. The log supplies a name and wall time, not an authenticated
incarnation or a monotonic sequence; a later timestamp alone cannot prove a new
runner, and a rewritten or truncated log cannot prove the old record disappeared.

A candidate protocol requires a durable, authenticated retirement intent for
one confirmed registration incarnation and its exact ID and session name. The
intent and the ordered retirement event need a crash-recoverable commit: a
restart must not admit a stale offline or discovered observation in between.
The fence must survive acknowledgement, journal compaction and restart, and
must be enforced at every source that can emit that ID, not just `listOffline`.
A fresh incarnation may clear or supersede the fence only with independently
trusted generation evidence and ordered admission; a matching name, log time,
or a fresh pane number is insufficient. Pending old events must not overtake
the retirement or resurrect the row after it. If the server accepts independent
producers for the same ID, collector-local ordering alone cannot supply that
property. The authority, cross-producer ordering and commit mechanism remain
unresolved; this candidate does not authorize a live mutation.

Before implementation, model crash at each fence/event/admission boundary,
acknowledgement loss, compaction and restart, stale queued events, rediscovery,
log replacement, new generation and other producers. Demonstrate both that the
old generation stays retired and that a separately authorized new generation
can appear. Existing tests show neither a durable fence nor the latter property.

### Server ownership source trace

In `fleet.go`, the batch handler processes a collector's events by offset under
fleet state: an ID owned by another collector is recorded as a conflict and
skipped if the owner device is missing or is not revoked. An event from the
same collector passes this ownership check, subject to offset validation and
persistence. A revoked owner permits another collector to take ownership. The handler assigns
`Owners[sid]` for a retirement as well as for an ordinary session event; it does
not make retirement an incarnation fence. Thus an accepted retirement followed
by a newer event from the same collector can recreate the row, as the offline
regression demonstrates. A different collector's attempted event is not proof
of a new incarnation merely because it eventually acquires ownership after
revocation. Conflict skips also advance that collector's offset, so a skipped
event must not be mistaken for an observation applied to the board.

This is a source trace of the current code, not proof of the deployed server's
version, ownership state, durable transaction boundaries or behavior after a
server crash. Before relying on it, test owner revocation and delayed batches,
failed state saves and restart, and the relationship between observation-store
writes and fleet offset persistence. A correct retirement fence must account for
same-owner later events and authorized ownership transfer; the ownership rule
alone does not establish the proposed generation ordering.

### Interruption boundary and authority candidate

The batch handler saves fleet state before processing, writes the observation,
then saves fleet ownership and offsets. A subprocess test kills the handler at
entry to that final save and reopens both stores: the observation is present
while the previous owner and offset remain. This is process interruption at one
boundary on the test host, not a power-loss test or proof of durability. A
separate injected-save test shows a competing collector can claim that ID before
the original retry, which is then skipped as a conflict while its offset advances.

A candidate server authority would serialize admission for each ID and commit
the authenticated owner, incarnation generation, retirement fence, accepted
event identity and offset with the observation as one recoverable transaction.
If a single atomic store is unavailable, a durable intent and replay protocol
must prevent competing admission until recovery has resolved the intent; merely
writing a journal without an enforced admission barrier is insufficient. Recovery
must be idempotent and preserve fences across compaction, and must not acknowledge
an event until its outcome and offset are recoverable together. The trusted source
and transfer rules for a new generation, transactional storage mechanism, failure
semantics and availability tradeoffs remain undecided. This is a design constraint,
not an implemented protocol or permission to retire live rows.

#### Recovery protocol candidate for review

One possible implementation uses a single durable, serialized server authority
log, with observation publication treated as a recoverable projection:

1. Authenticate the collector and validate its expected offset and the current
   owner and generation under the authority lock. For an accepted event, append
   an immutable intent containing the producer, offset, ID, generation, exact
   observation payload and digest, and the resulting ownership or retirement
   decision. A conflicting decision must also be recorded with the offset it
   consumes. The intent must be durably committed before it permits a projection.
2. Apply the exact intent idempotently to the observation projection, using a
   stable event identity scoped to producer and offset. Commit completion and
   the resulting offset in authority state before acknowledging. A retry with the
   same event identity but different payload is an error, not a second decision.
3. On restart, recover the authority log before admitting requests or exposing a
   projection as current. Replay committed incomplete intents in authority order;
   if the log or projection cannot be verified or repaired, fail closed and make
   the affected view unavailable or explicitly unknown. Do not let another
   producer acquire an ID while its prior committed intent is unresolved.
4. A retirement records the generation's tombstone in the same ordered authority
   and rejects later old-generation events, including delayed or rediscovered
   events from the same producer. Reuse requires a separately authenticated grant
   for a strictly newer generation; ownership revocation alone is not such a grant.
   The source and lifecycle of those grants remain to be established.

The design must define atomic durable append, replay and checkpoint validation,
including truncation, corruption, fsync and directory-sync failures, disk full,
and uncertain success after an I/O error. Checkpoints may discard intents only
after all materialized effects and tombstones are recoverable from a validated
snapshot. All mutation entry points and readers must obey the authority barrier;
the current in-process fleet lock and separate `collectors.json` and observation
store do not provide it across restart. Prove the protocol with interruption at
every transition, lost acknowledgement and changed-payload retry, competing and
revoked producers, retirement and delayed old events, authorized new generation,
checkpoint/compaction and damaged or unavailable storage. This remains an
unimplemented candidate, with availability and migration decisions outstanding.
