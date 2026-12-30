# Harnessdoctor 0.7.0-alpha.7 · Engineering review d719

30 December 2026 · **Source only. Production activation blocked.**

One user-facing Rust binary, harnessdoctor, with a TypeScript/React dashboard. Native Dostoevsky persists the telemetry history, sender outbox and receiver receipts. Demo state is in memory. The source archive contains no Go files. Git and tmux are still external dependencies. The 190-file migration inventory in docs/go-migration.tsv records original file hashes, functions, Rust destinations and gaps. Removing Go from this distribution does not establish behavioral parity.

## Operator experience

The original navigation rail, dotted canvas, palette, type, borders, shadows, tables, detail views and dark theme remain. Select fleet counts to filter, press F to find a session or repository, and use / or Command/Control + K for the original palette. Repository counts distinguish missing coverage. Scope survives reload. The live changes dialog links back to sessions and holds up to 100 transitions seen by this page. Pause freezes the view while the board continues to receive updates. For replay across reloads use the CLI watch cursor. See OPERATOR.md and docs/commands.json.

Of 26 original app files, 20 are byte-identical and six were adapted. telemetry.tsx is new. See docs/UI-comparison.tsv and docs/previews. Screenshots use isolated fixtures. UI tests cover the keyboard shortcut conflict, filters, live transitions, pause and resume, mobile, theme, owner approval and existing routes. The npm package retains the original UI package version. The CLI reports the engine version.

## Decisions on the attached review

### A · Collector hot path

Agreed. An opt-in persistent tmux control client pipelines listing and numeric pane captures, checks reply framing, limits response sizes and falls back to polling on failure. It coalesces notifications for 75 ms and reconciles every 30 seconds. Linux samples descendants of cached dirty roots when possible. Where procfs lacks child lists it reconstructs the tree from parent IDs and filters unrelated processes. Discovery still requires broader sampling. The repository worker publishes a generation counter so idle ticks skip inventory copies. Within a capture batch identical screens can share classification while process evidence remains individual. Forwarders recording local history skip building web-only detail.

I would reject a guaranteed two-syscall cost or sub-0.50% prediction. Pipe fragmentation, kernel visibility and persistence vary. The fixture uses one external startup listing and in-band listings thereafter. It excludes the still-running simulated terminal from collector CPU. Require whole-system evidence with real tmux, distinct screen contents, missing kernel features and polling fallback before promotion.

### B · Repository graph

Agreed on dense commit IDs and 64-branch batches. The engine explicitly topologically orders the DAG, rejects cycles, propagates reachability bit masks and counts ancestors with bit planes. That avoids relying on timestamp order at merges. Graph propagation costs O(ceil(B/64) × (V + E)) plus counting and input processing. The 50,000-vertex bound remains. A 25,000-commit, 200-head stacked-history test exercises the previous limit. No claimed speedup factor. Profile representative merge graphs before adding chain compression.

### C · Enrollment and receipt capacity

Agreed on durable, five-minute idempotency. An approved enrollment stores the reply and a digest binding the exact request, answer and signed proof. A duplicate can recover the response across restart. Changed proofs and revoked devices fail. Expired metadata is removed on subsequent registry publication. The CLI retries interrupted delivery and can resume with a private pending descriptor and the same answer on stdin. The descriptor omits the answer and secret key bytes.

I disagree with recycling offsets or relying on a single shared retention cursor. A new collector gets a separate Dostoevsky journal keyed by public key. Slow collectors cannot hold another collector's journal open for retention. Readers consume no new receipt topics. Older stores keep their existing topic declarations. This removes the 32-entry registration ceiling at the cost of extra directories, handles and recovery work. The test enrolled 36 mixed identities across restarts. That does not measure 36 simultaneous publishing collectors. Rate limits still apply.

### D · Replay protection

Agreed on per-device locking and fixed 24-byte records. The fleet lookup releases its lock before device persistence. Each accepted nonce is synced, with atomic initial publication and compaction at 16,384 records. The window accepts up to 8,192 live entries over 120 seconds. Torn records fail closed. I prefer compaction over in-place wraparound because unexpired entries must survive crashes. Keep replay checks on signed writes too. A duplicate sequence may still affect liveness even when no event is appended.

### E · Apple Silicon

Agreed on native process and socket access for the live engine. hd-darwin isolates libproc, argument extraction, PID revalidation, Mach time conversion and CLOSE_WAIT inspection. Its build script derives socket layout constants from the Apple SDK via clang IR. No helper executable is installed. The Linux build excludes native Darwin code. Apple compilation, actual permissions, socket accuracy and CPU are unverified. Separate census diagnostics still require review for utility use. Require native SDK compilation and controlled comparisons on Apple Silicon before any macOS performance claim.

## Migration and policy gaps

| Unfinished or deliberately changed | Reason and stronger approach |
|---|---|
| Go collector outbox archive, pending facts, cutover markers, compaction, wire base and dropped ranges | Inferring a new offset can silently duplicate or skip telemetry. Keep old writers authoritative. Freeze a copy, reconcile each receiver's accepted floor and pending records, and prove repeatable drain under interrupted delivery before switching. The server importer does not convert a pending collector queue. |
| Legacy fleet, claims, recovery credentials and pairing wire compatibility | New device profiles and consent grants require a new handshake. Existing Go devices cannot use it unchanged. Rehearse side-by-side enrollment and compare signed receipts before retiring each identity. |
| Historical data beyond retained observations | Device ownership, Git registers, older board snapshots, checkpoints, alert delivery positions and consumer cursors are not imported. Preserve the full original archive. Validate the retained range and last states, rebuild live inventory and reconcile outstanding alerts independently. |
| Automatic activity on discovered logs | Automatically exporting newly discovered text widens disclosure without an explicit path decision. Keep sharing disabled on boot and require two-sided consent. Automatic discovery should require separate scoped permission and expiry. |
| Git and provider parity | The Rust owner worker uses broker-supplied installation tokens. It does not mint tokens from an app signing key or shell out to a credential CLI. Live provider permissions, per-branch association coverage, large graph limits, remote links and stale cache behavior require qualification on representative repositories. GitHub polling is separate from live local telemetry. |
| Legacy presentation and helper commands | Earlier command flags, hand-authored HTML forms, no-script behavior, exact message text, terminal echo management, license pages and provider-specific account discovery are not fully reproduced. Keep one discoverable CLI. Use private pipes, browser approval and explicit migration adapters where a real client needs them. Regenerate dependency notices and the Unicode table tool before release. |
| Platform telemetry, durability and adaptive load | Real tmux, Linux Unix sockets and SOCK_DIAG, native macOS process and socket behavior, full disk pressure, sustained large-store restart and long-term retention need a managed runner. Fixture timings cannot establish production capacity. |
| Identity and notifications | OIDC and alert retries have local tests. Live OpenPassword registration, passkey recovery, immediate upstream revocation and OpenAgentInbox deduplication remain external. Local passkey code is inactive. Avoid a second production identity authority. |
| Host lifecycle and release | Local verification and migration do not authorize host mutation. Nonlinear must own account creation, unit migration, drift checks, signed release delivery, protected staging, atomic switch and rollback. No production trust root, Apple signing, notarization or live rollback was exercised. One-click activation stays blocked. |
| Original Go tests and dependencies | Rust uses its own native Dostoevsky implementation. Unused vendor APIs were not separately ported. All 58 v1 fixture files have Rust references, including the 13 previously missing. The 98 Go test files have not been proven equivalent case by case. Keep differential runs and real kernel tests as release gates. |

## Evidence and decision

The isolated non-root Linux staging area was outside the managed gate infrastructure. These results do not authorize deployment.

| Check | Result |
|---|---|
| Rust release workspace, serial and concurrent | Each had 249 passes, one failure and five ignored. census_live_socket_entries failed with EPERM. The separate forced diag_live_socket probe failed because SOCK_DIAG was unavailable. |
| UI | Production export, typecheck, 11 unit tests, browser scenarios and design token lint passed. The final mounted table changed in 307 ms without a reload or session refetch. A separate SSE test measured 234 ms. Single observations only. |
| Simulation | One sweep of 1,040 simulated panes took 120 ms. |
| Five-minute outage | Two development runs recovered 2,220 ordered transitions each over 74 simulated panes. Collector plus reaped children consumed 0.837% then 0.757% of one core. The latter included 36 in-band listings. Both failed the strict <0.70% threshold. These runs predate the last fallback filtering change. The final 40-second smoke run recovered 296 changes at 0.90% CPU. Its duration cannot qualify that threshold. |
| Storage and enrollment | Restart, malformed tail, revocation, lost response, signed relay, owner consent, alert retries, path migration and 620 historical Go fixture observations tested locally. No operator inventory was accessed. |
| Delivery | Static policy and contract mapping checks cover the source package. SHA256SUMS inventories source and evidence. It is unsigned. The evaluation allows neither production installation nor live rollback. |

Keep alpha status. Rerun the unchanged five-minute CPU gate on a leased host with kernel support. Measure the collector, persistent tmux client and server separately. Compare process scans, command wakeups, outbox syncing and relay retry CPU before changing durability or refresh cadence. Verify native macOS behavior, completed migrations and signed recovery rehearsals before promotion.

See tests/*-results.txt for raw observations, docs/history for earlier reviews, MIGRATION.md for data boundaries, ROUTES.md for HTTP dispatch, and scripts/gate.py for the managed test procedure.
