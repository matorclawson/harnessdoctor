# Harnessdoctor · Local qualification and signing handoff

**30 December 2026 · 0.7.0-alpha.7 · d719 · Source only · Production activation blocked**

**Runner assignment.** Qualify the same source on native Linux x86-64, Linux ARM64, macOS Intel and macOS Apple Silicon. Return four independent reports and a cross-platform reconciliation. The local signing team owns signing and notarization evidence. No publication, change of authority or replacement of an existing deployment is authorized here.

| Input | Expected value |
|---|---|
| Archive | `Harnessdoctor-Source-d719.zip` |
| SHA-256 | `0802ccab761f0169e569fc147361236ff1d4c65a006b440783b064391934139c` |
| Extracted root | `ac.zeo.harnessdoctor/` with 437 files listed in SHA256SUMS plus the inventory itself |
| Reference | Original Go 0.6.7 and its original TypeScript dashboard. Keep the original archive and any existing deployment intact. |
| Product | One entrypoint `harnessdoctor`. Roles `ac.zeo.harnessdoctor.server` and `ac.zeo.harnessdoctor.collector`. |
| Immediate blockers | CPU over budget, unavailable kernel probes in prior sandbox, Darwin unqualified, platform-specific assertion in the gate, incomplete legacy cutover and absent signed host rehearsal. |

**How to use this document.** Part I records engineering work. Part II assigns unresolved work and acceptance evidence. Part III is the runbook, signing procedure and return form. Appendices contain individual test names, contract fixtures, CLI and HTTP inventories, and the original Go file disposition. Paths are relative to the extracted source unless absolute. Historical results are observations from isolated development runs. Every blank checkbox needs a new runner result. This handoff adds documentation only.

# I. Engineering record

## 1. From the supplied tree to d719

| Iteration | What changed | Why it matters |
|---|---|---|
| 0.6.7 assessment | Traced Go handlers, capture, classification, storage, authentication, repository views, delivery, tools and tests against existing Rust crates and browser components. | The final inventory distinguishes 77 product files, 98 tests, 14 dependency files and one generator. A file mapping alone cannot establish behavior. |
| alpha.1 · a71e | Assembled an initial Rust service around existing Rust census and state logic. Connected grouped pane capture, process evidence, usage tails, state derivation, repository inspection, history and a first dashboard. | The early replacement UI lost detail. It was removed in the next iteration. |
| alpha.2 · a2f4 | Restored the original Next.js UI, integrated the live Rust board, owner setup and sign-in. Added bootstrap plus cursor-based SSE, recovery polling, signed change delivery and repository refresh. | Preserved tables, charts, theme, palette and detail navigation. Full bootstrap remains necessary for stale cursors and missed removals. |
| alpha.3 · b73e | Consolidated operator, collector, reader, diagnostics and storage workflows under one executable. Added machine-readable discovery, bounded summaries, attention, status, resumable watches and recovery errors. Integrated native Dostoevsky. | An agent can inspect the schema, read a snapshot and resume changes without installing separate clients. The earlier role home became a migration input. |
| alpha.4 · 6c91 | Moved delivery to source only. Added canonical layout resolution, legacy reads, migration and backups, signed bundle checks, ownership boundaries and a managed gate. Hardened signed receipt recovery and device replay handling. | Installation and upgrades stop before activation. The first five-minute fixture recovered all changes at 4.347% CPU. |
| alpha.5 · 8e42 | Added control-stream invalidation, caching, segmented history and restart recovery, cursor error reporting, resumable migration publication and durable alert retry. | Recovery was exercised after forced termination. A development outage run measured 1.09% CPU. |
| alpha.6 · b642 | Improved machine identity, evidence attribution, repository and worktree linkage, GraphQL provider data, two-code enrollment, reader access and consensual activity. Added retained Go server import, fixture mapping and lock-order fixes. | All 58 contract files now have literal references. The importer verifies the reopened destination. The collector outbox is a separate migration problem. |
| alpha.7 · d719 | Pipelined tmux control requests, filtered Linux process trees, repository generations, batched graph reachability, durable pairing retry, keyed receipts, per-device replay logs, Darwin FFI and dashboard improvements. | Current review target. Long run recovered 2,220 changes at 0.757% CPU before the last fallback correction. |

## 2. What the candidate does

1. **Observe without controlling harnesses.** The collector loads configured rows and optional discovery, samples tmux and process trees, classifies visible states and combines usage, mail, context, activity, helper, offline and previous-state evidence. Preserve unknowns when evidence is absent. CLI families are Codex, Claude Code, AGY, none and custom. The harness must remain read-only.
2. **Reduce steady-state work.** Opt-in controlSession batches notifications for 75 ms. The collector uses framed list and numeric capture requests, bounded replies and timeouts. It reconciles at topology changes and every 30 seconds, with polling fallback. Dirty Linux roots use task child lists where available. A corrected parent-ID fallback removes unrelated processes. Identical screen classification can be shared within a batch. Process evidence stays individual. The repository generation counter avoids idle copies.
3. **Deliver and retain.** Local history is optional for forwarding collectors. Durable sender queues, signed HTTP, acknowledgements, retries, receiver journals and projections separate observation from delivery. Native Dostoevsky stores observation and repository history, outbox and receipts. The segmented option also tracks alert events and recovery state. A new enrolled collector gets its own keyed journal. Readers consume no new receipt topic. The demo is in memory.
4. **Protect state and privacy.** Per-device locking avoids holding the fleet lock across disk writes. Replay records are 24 bytes, synced on acceptance, compacted at 16,384 records with an 8,192-entry live limit over 120 seconds. Older JSON nonce records remain readable. Pairing binds completion to request, answer and proof for five minutes. Pending client state omits the answer and secret key bytes. Revocation invalidates retries. Owner and collector both consent to ephemeral text from explicitly configured logs. Normal observations must exclude raw panes, transcript text, secrets and email addresses.
5. **Track repositories.** Local Git inventory, worktrees, changes, branch relationships, session linkage, filesystem watches and reconciliation are separate from GitHub polling. Dense commit IDs, explicit topological order and 64-head masks share traversal work. Graph propagation is O(ceil(B/64) × (V + E)) plus counting and input. The bounded graph has a 50,000-vertex limit. The owner worker uses broker-provided installation tokens, paginates GraphQL and surfaces partial results, staleness, rate limits, PR age and CI evidence. Provider polling is normally five minutes.
6. **Serve operators and agents.** Rust serves the exported TypeScript UI and typed API. A bootstrap snapshot is followed by cursor-ordered updates, removals and recovery. CLI schema 2 exposes commands and exit classes. Owner setup, private sessions, legacy password upgrade, TLS and Host checks, OpenPassword OIDC/PKCE integration, logout and signed collector or reader access are distinct flows. The alert bridge retries with stable tuple-derived idempotency keys.
7. **Preserve the interface.** Of 26 original app files, 20 are unchanged by hash. Adapted files are board.tsx, controls.css, document.tsx, layout.tsx, palette.tsx and repotable.tsx. Added owner views/styles and telemetry.tsx. Retained the dark rail, dotted canvas, typography, strong borders, shadows, dark mode and dense tables. Count filters, F for filtering, / and Command/Control + K for search, repository scope persistence and a pausable last-100 transition list improve navigation. Pause affects the view only. Durable history requires a cursor.
8. **Respect host boundaries.** Rust resolves paths, verifies manifest bytes and hashes, and supports isolated migration. OpenPassword owns access and credentials. Nonlinear owns provisioning, drift checks, deploy and rollback. Pomar provides isolation. Harnessdoctor reports telemetry. TypeScript serves the browser. Python and Node provide test/build tooling. Git, tmux, native dependencies and platform utilities remain. The Darwin wrapper isolates unsafe FFI and derives SDK layout constants with clang at build time.

## 3. Evidence already available

| Development check | Result and limit |
|---|---|
| Linux x86-64 release workspace | Serial and concurrent each yielded 249 passes, one failure and five ignored. Same cases in two modes. Unix socket bind failed with EPERM. The separately forced SOCK_DIAG probe also failed. |
| UI | Export, typecheck, 11 tests and token lint passed. Mounted update 307 ms without reload or session refetch. Separate SSE observation 234 ms. These are individual samples. |
| Scale | 1,040 synthetic panes in 120 ms, 521,100 snapshot bytes. The 100-screen release test measured 3.670 ms serial and 1.806 ms concurrent. |
| Outage | Two 300-second development runs recovered 2,220/2,220 transitions each at 0.837% and 0.757% of one core. Both failed the strict <0.70% threshold. Final 40-second smoke recovered 296/296 at 0.90%. Workloads and builds changed between iterations. |
| Recovery and consent | Tested lost enrollment response, 36 mixed identities across restarts, revocation, ordered replay after kill, duplicate rejection, alert retries, withdrawal, migration and 620 retained Go fixture observations. No 36-writer concurrency claim. |
| Packaging | Archive checksum, extraction, static policy and contract map passed. Source contains zero Go files and one Cargo binary target. No signed executable, notarization ticket or live deployment evidence accompanies it. |

Evidence files under tests are build-results.txt, workspace-results.txt, concurrent-results.txt, integration-results.txt, intermediate-results.txt and outage-results.txt. The serial file appends the separately forced socket test. Count it separately. docs/previews contains fixture screenshots. docs/history contains prior reviews. Earlier alpha instructions are historical only.

# II. Pending work and decisions

**Priority convention.** P0 blocks the stated qualification or safe cutover. P1 needs resolution before the affected feature is advertised or enabled. P2 is proposed follow-up. A runner should attach failing evidence and identify its owner. Fixes produce a new revision with a new digest.

| ID | Owner and open work | Closure evidence |
|---|---|---|
| P0-01 | Collector team · CPU and coverage | Meet the unchanged 300-second gate on both Linux architectures. Profile real tmux and report persistent client, server and child costs separately. Preserve sampling, durability and event ordering. |
| P0-02 | Kernel runners · socket evidence | Pass Unix socket census and forced Linux SOCK_DIAG under the dedicated unprivileged account. Separate missing host capabilities from implementation failures. |
| P0-03 | Darwin team · FFI and harness portability | Compile and execute on Intel and Apple Silicon. Verify PID reuse, argument bounds, time conversion, ownership, socket state and utility fallbacks. Fix the Linux-only assertion described below and audit all other conditional tests. |
| P0-04 | Storage team · pending Go sender migration | Implement or rehearse a supported drain covering archive, pending facts, wire base, acknowledgement floor, compaction, dropped ranges and cutover markers. Reconcile per receiver under restart. No inferred offsets or forced reset. |
| P0-05 | Migration owner · historical state | Preserve device ownership, old claims, recovery material, Git registers, older boards, checkpoints, consumer cursors and pending alerts externally until migrated or reconciled. Establish a signed-off disposition for every excluded class. |
| P0-06 | Identity owner · live services | Register the approved OpenPassword client and test real callback, reset, subject restriction, key rotation, revocation and expiry. Re-enroll legacy devices. Verify real inbox deduplication and delivery receipts. |
| P0-07 | Release team · host integration | Produce approved Nonlinear profiles, protected trust provisioning, service labels, account and ACL checks, drift denial, signed downloads, immutable staging, health switch and rollback rehearsal. Updates UI currently verifies only. |
| P0-08 | QA · functional equivalence | Map all 98 Go test files to executed Rust/API cases, differential evidence or explicit retirements. Inventory fixture assertions individually. Resolve any differences affecting telemetry, security or data retention. |
| P1-01 | Storage · scale and failure | Test disk exhaustion, short writes, kill boundaries, long retention, large restart, checkpoint cost, handle growth and concurrent collectors. Exercise old 32-topic stores and new keyed journals. |
| P1-02 | Repository team · provider parity | Verify branch associations, remote links, pagination, rate resets, stale data, provider permissions, graph truncation, high churn and many worktrees on representative repositories. |
| P1-03 | UX and CLI · legacy semantics | Compare old flags, message and error semantics, no-script summaries, legacy HTML forms, terminal echo, license views, account discovery and keyboard/accessibility flows. Use explicit adapters for required client behavior. |
| P1-04 | Privacy and identity · deliberate limitations | No automatic transcript sharing from discovery. Keep it opt-in. Local passkey code is inactive. Validate provider-mediated recovery. Document exactly what activity filtering can expose. |
| P1-05 | Build team · maintenance | Regenerate notices, audit licenses and dependencies, replace the Go Unicode refresh generator, review remaining ps/lsof paths, and prove builds from pinned clean caches. Unused Go dependency APIs were not replicated. |
| P1-06 | Platform team · real workloads | Validate adaptive load, long-idle process-only changes, mail, stalled commands, helper attribution, control fallback, multi-session coverage, and local Git events during provider outages. |
| P2-01 | Performance team · next measurements | Add continuous latency and CPU percentiles, allocations, bytes read/written, queue depth, disk growth, RSS, wakeups and time to first reliable status. Measure before adding graph compression or changing retry cadence. |
| P2-02 | Product team · usability | Consider explicit lag and data-source indicators, recovery guidance for cursor gaps, and a durable cross-reload change view with a bounded query. Keep the existing visual language and data density. |

**Decisions to retain.** Reusing revoked slots risks offset aliasing. Independent journals trade more handles for separate retention and recovery. In-place nonce wrap risks overwriting live entries. Keep synced compaction and replay checks on writes because a duplicate could refresh liveness. Explicit graph ordering handles merges and skewed timestamps. Require measured CPU and native platform results before predicting a lower budget. Maintain one binary even when adding migration operations.

# III. Runner instructions

## 4. Target matrix

Interpret x86 as x86-64 and ARM as ARM64. The verifier supports the four labels below. It has no platform IDs for 32-bit x86, armv7 or a universal tarball. Record native versus translated execution. Cross-compilation is useful build evidence only.

| Lane | Native Rust host | Manifest platform | Required extra checks |
|---|---|---|---|
| L-X | x86_64-unknown-linux-gnu | linux-x86_64 | procfs, sockets, 300 s outage, systemd paths |
| L-A | aarch64-unknown-linux-gnu | linux-aarch64 | Same checks on ARM hardware, alignment, timebase and storage replay |
| D-X | x86_64-apple-darwin | darwin-x86_64 | Intel SDK, libproc layouts, launchd paths, signed Intel smoke |
| D-A | aarch64-apple-darwin | darwin-aarch64 | Native Apple Silicon, no Rosetta substitution, Mach timing, signed ARM smoke |

Use a disposable, managed test host or approved Pomar guest. No root application, gate, production inventory, raw SSH credentials or globally installed helper. Keep enterprise macOS and production free of unsigned evaluation execution. Where the environment disallows locally built test binaries, use an isolated authorized build/test guest and the separate signer for host smoke. The supplied gate immediately executes compiled tests and has no signing interposition step. Report a blocked lane if only a restricted host is available.

## 5. Preflight and automated run

- [ ] Confirm the approved runner profile, dedicated account, native architecture, OS and kernel build, filesystem and free disk. Record CPU model, power mode, core count, RAM, tool versions and relevant host restrictions. Record the exact archive hash against a trusted handoff copy. Internal checksums alone cannot authenticate a download.
- [ ] Linux uses ac-zeo-runner under /srv/ac.zeo/runners. macOS uses ac-zeo-gate under /Users/Shared/ac.zeo or /Volumes/ZeoWorkCS/ac.zeo. Keep every checkout, scratch directory, temporary home, cache and result on designated disk. Run one lane per host. The gate takes base/host.lock itself. Do not pre-lock that same file around make verify.
- [ ] Ensure cargo, rustc, node and npm resolve beneath /opt/ac.zeo/toolchains. The Rust workspace declares 1.97. Check the actual pinned compiler and Node 24+ against lockfiles. Provision make, Python 3 available as python3 and python, cryptography, Playwright, compatible Chromium, Git, tmux, OpenSSL with req -addext, native build dependencies and approved dependency caches or mirrors. Darwin needs Xcode command-line tools, SDK, xcrun and clang. Set CHROME to the approved browser path when needed. The gate replaces HOME. Avoid dependencies on a personal browser cache or a user rustup shim.
- [ ] Require loopback TCP, Unix domain sockets and process observation. Linux needs NETLINK_SOCK_DIAG. Confirm the isolated test ports are free. Disable inherited product configuration, secrets and Python optimization. Python -O would remove assertions. Use a clean extract per lane. Put logs outside that extract.

**Bash example for an already provisioned runner.** Set ARCHIVE to the absolute input path. Use a fresh working directory under an allowed base. Select the alternate Darwin base if provisioned. This verifies input before extraction and preserves a failing exit status.

```bash
set -euo pipefail
umask 077
case "$(uname -s)" in
  Linux) BASE=/srv/ac.zeo/runners ;;
  Darwin) BASE=/Users/Shared/ac.zeo ;;
  *) exit 2 ;;
esac
: "${ARCHIVE:?absolute source ZIP path required}"
RUN="$BASE/ac.zeo.harnessdoctor/reviews/d719-$(uname -m)-$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "$RUN/tmp" "$RUN/results"
export TMPDIR="$RUN/tmp" TEMP="$RUN/tmp" TMP="$RUN/tmp"
unset PYTHONOPTIMIZE HD HD_SCOPE HD_CONTROL HD_SEGMENTED HD_OUTAGE HD_REQUIRE_CPU
cd "$RUN"
python3 - "$ARCHIVE" <<'PY'
from pathlib import Path, PurePosixPath
from zipfile import ZipFile
from hashlib import sha256
import sys
p = Path(sys.argv[1])
if sha256(p.read_bytes()).hexdigest() != '0802ccab761f0169e569fc147361236ff1d4c65a006b440783b064391934139c':
    raise SystemExit('source digest mismatch')
with ZipFile(p) as z:
    if z.testzip() is not None: raise SystemExit('bad ZIP')
    for n in z.namelist():
        parts = PurePosixPath(n).parts
        if not parts or parts[0] != 'ac.zeo.harnessdoctor' or '..' in parts:
            raise SystemExit('unexpected member')
    z.extractall()
root = Path('ac.zeo.harnessdoctor')
entries = (root/'SHA256SUMS').read_text().splitlines()
if len(entries) != 437: raise SystemExit('wrong inventory')
for line in entries:
    digest, name = line.split('  ', 1)
    if sha256((root/name).read_bytes()).hexdigest() != digest:
        raise SystemExit(name)
print('Verified',len(entries),'files')
PY
cd ac.zeo.harnessdoctor
make verify 2>&1 | tee "$RUN/results/verify.log"
```

**Interpretation.** scripts/gate.py checks the account, checkout and tool paths, locks the host, sets the product scratch root and private temporary HOME, then runs policy, npm ci --ignore-scripts, UI build, typecheck, TypeScript tests, token lint and locked release build. Early failures stop the gate. Later failures are collected. It runs all workspace release tests concurrently and serially, forces the Linux diagnostic, requires fixture mappings and runs the integrations below. It leaves the application at BASE/ac.zeo.harnessdoctor/target/release/harnessdoctor. Capture its hash and archive the results before the next job can reuse that target. Use isolated hosts or runner scheduling to prevent overwrites. Record any steps skipped after an early exit.

**Known Darwin assertion.** tests/operator_cli.py checks that system config starts with /etc/ac.zeo/apps/ac.zeo.harnessdoctor/ on all platforms. install.rs selects /Library/Application Support/ac.zeo/harnessdoctor/ on Darwin. Run the original first. For a separate corrective patch select the expected prefix by OS and assert the full role path and sessions.json. Retain Linux coverage. Report both digests and rerun. Do not redirect macOS config to satisfy this assertion. Also inspect Unix socket pathname length under the actual TMPDIR, Python availability, executable policy and fixture utility differences.

## 6. Automated coverage checklist

- [ ] Confirm exactly one binary target, zero Go source or modules, approved names and no backup/debug artifacts. Inspect the final tar contents independently. The static policy has directory exclusions and cannot prove runtime containment.
- [ ] Confirm UI export precedes Rust compilation. Run all 11 named browser-logic tests in Appendix A, TypeScript typecheck and design token lint. Compare browser screenshots with docs/previews and the original UI.
- [ ] Run both workspace modes with --locked --release --workspace --no-fail-fast and --nocapture. Second run adds --test-threads=1. Include doc-tests and capture any target with zero tests. Compare named cases against Appendix A. Platform-specific totals can differ. Require a reason for every missing case.
- [ ] Linux must separately pass evidence::diag_live_socket. The ordinary workspace intentionally ignores it. Preserve raw evidence if blocked. Do not grant root to work around EPERM.
- [ ] Run scripts/contracts.py --require-mapping and compare the generated rows with docs/contracts.tsv. For each fixture record executed assertions, matching results, differences and coverage owner. A string reference can occur in an unexecuted branch.
- [ ] Four hd-watch live model cases are outside make verify. Use only an approved isolated model endpoint and synthetic inputs. Record model identifier, revision, latency and verdicts. If the feature is excluded, record the exclusion. Never send operator panes. Within a managed job with the same lease, toolchain, caches and temporary paths, run from rust after provisioning HD_WATCH_OLLAMA_URL and HD_WATCH_MODEL.

```bash
cargo test --locked --release -p hd-watch --test live -- --ignored --nocapture --test-threads=1
```

| Result | Suite under tests/ | Required observation |
|---|---|---|
| [ ] | live.mjs | A synthetic pane changes from approval to working over SSE. Record delay and ordered cursor. |
| [ ] | relay.mjs | Signed delivery, rejection of an untrusted server key, outage replay and restart. |
| [ ] | scale.mjs | 1,040 rows, 512 retained events and every row waiting for approval. Record sample time and payload bytes. |
| [ ] | operator_cli.py | Schema, paths, dry runs, unsafe bind refusal, dual reads, backups, migration repeatability, agent queries, stale cursors and storage reopen. |
| [ ] | tls.py | Pinned local TLS succeeds. Check the negative trust case separately. |
| [ ] | withdraw.py | Previously retained repository paths disappear after withdrawal and replay. |
| [ ] | browser.py | Sessions, attention, detail, repositories, worktrees, setup, settings, devices, keyboard, filters, reload, responsive and dark views. |
| [ ] | owner.py | Owner bootstrap, restricted API, CLI session permissions, legacy password upgrade and logout. |
| [ ] | live_ui.py | Mounted row updates without reload or session refetch. Transition history and pause/resume work. |
| [ ] | crash_replay.py | Terminate after receipt, recover in order, reject nonce replay and repeat restart. |
| [ ] | oidc_flow.py | HTTPS, authority pinning, reset, PKCE request, callback state, local-login isolation and foreign issuer rejection. |
| [ ] | alerts.py | Same alert ID and body after a crash, typed HTTP/SSE errors and health counters. |
| [ ] | pairing.py | Browser approval, key mismatch, signed access, heartbeat, revocation, privacy, retry after lost reply and 36 mixed enrollments. |
| [ ] | import_go.py | Torn frame and overwrite refused. Recover 620 observations starting at offset 100, repository history and native reopen. |
| [ ] | outage.py | Linux gate uses HD_CONTROL=1, HD_SEGMENTED=1, HD_OUTAGE=300, HD_REQUIRE_CPU=1. Verify exact per-seat sequence, privacy marker and CPU. |

## 7. Manual and additional qualification

The following checks extend the supplied automation. Mark each PASS, FAIL, BLOCKED or N/A with evidence. Record the native lane and build digest. Do not mark simulated results as live observations.

### Telemetry, performance and platform evidence

- [ ] T01 · Run real attached and detached tmux sessions with Codex, Claude Code, AGY, custom and plain shells. Include split panes, multiple servers, alternate sockets, duplicate names, Unicode, long lines, resizing, renaming, disappearing panes and rapid PID reuse. Observe only. Confirm no keystrokes, session resizing or terminal content persisted.
- [ ] T02 · Script approved synthetic transitions through startup, working, approval, waiting for input, idle, stuck, offline, gone, recovery and unknown evidence. Check state, rule, since, freshness, token/context data and process evidence. Distinguish silent long-running work from a stalled prompt. Exercise helper wrappers, stopped children, missing logs, rotation, malformed rows, quota, unread mail and disappearing inventory.
- [ ] T03 · Exercise in-band captures and listing with distinct and identical screens. Verify initial listing, notification bursts, oversized lines, malformed frames, timeout, disconnect, restart, topology reconciliation, control-disabled polling and other-session changes. Compare 75 ms coalescing and 30 s full-refresh behavior to timestamps. Inspect child processes to detect unexpected repeated spawning.
- [ ] T04 · Linux checks include readable and hidden task children, parent filtering, foreign UID exclusion, cycles, zombie processes, vanished PIDs and known TCP CLOSE_WAIT versus healthy sockets. Test restricted diagnostics separately. Missing evidence must stay unknown.
- [ ] T05 · On both Macs verify native libproc compilation and SDK constants, owned and inaccessible processes, empty and long argv, no environment disclosure, parent/child mapping, PID start-time identity, Mach CPU conversion, FD enumeration and TCP CLOSE_WAIT. Compare with independent controlled observations. Record any ps or lsof subprocess use by command. Test the final signed binary under intended permissions.
- [ ] T06 · For each Linux lane run the full outage on idle dedicated hardware. 74 panes × 30 changes over 300 s gives 2,220 transitions. Require every per-pane state in order after recovery and CPU strictly below 0.70% of one core. CPU equals 100 × delta of collector user, system and reaped-child CPU seconds divided by elapsed wall seconds. Record raw ticks and clock rate. The measured scope excludes the persistent viewer and remote server. Measure them separately. Repeat three times as a recommended stability check and report every run.
- [ ] T07 · Darwin needs an equivalent native measurement because outage.py reads Linux procfs. Reproduce the same cadence, receiver interruption and assertions with a Darwin process-accounting adapter. Account for reaped children without double counting. Report CPU scope and omissions. No Darwin result can be inferred from a Linux pass.
- [ ] T08 · Compare polling and control, classic and segmented receiver, low and high churn, 1/74/1,040 panes and distinct multi-host content. Check the release 100-screen mean below 5 ms. Record end-to-end p50/p95/p99 notification-to-visible latency, CPU, RSS, disk, descriptors, backlog, reconnect and drain time. A 120 ms sweep is a historical sample. It is not an SLA. Include an overnight soak and a slow reader.

### Storage, replay and migration

- [ ] S01 · Restart empty, populated and large journals. Verify ordering, snapshots plus tails, damaged checkpoint handling, offsets beyond memory cache, retention, cursor expired/ahead and retained-read errors. Check repeated recovery after forced termination at enqueue, sync, receipt, projection, acknowledgement, checkpoint and compaction boundaries.
- [ ] S02 · Exercise full and read-only disks, short writes, torn and corrupt frames, exhausted queue budget, permission changes, lock contention and duplicate writers. Verify refusal is visible and accepted backlog remains recoverable. Compare event counts and content hashes across copies reopened on the other architecture.
- [ ] S03 · Test >32 active publishing collectors simultaneously, slow and revoked collectors, readers, ID/key collisions, high enrollment rates, old unmarked 32-topic journals, new key-v1 stores, missing or altered markers and per-device isolation. Monitor open handles, retention and startup memory.
- [ ] S04 · Exercise legacy nonce JSON alongside binary records, restart, 120-second expiry, skew, 8,192 live entries, compaction at 16,384, partial final record, failed sync and repeated signatures. Duplicate delivery must leave stored state, cursor and freshness correct.
- [ ] S05 · Stop writers on disposable copies. Back up and hash the whole instance, including receiver folder, paired.json, device journals, revocations, .nonces, .replay, history and sibling .receipt-layout. Keep keys in approved custody. Refuse ambiguous or modified copies. Never run an older writer on converted storage.
- [ ] S06 · For alpha.3 user homes run migrate-paths --service server --dry-run and repeat for collector. On isolated copies repeat without --dry-run, then repeat again. Verify read-only fallback warning, canonical precedence, invalid canonical refusal, rebasing, modes, logs and backups. Kill at each publication boundary and check migration-intent.json recovery, conflicting hashes and post-migration health.
- [ ] S07 · For alpha.2 journals exercise storage migrate --from FILE --history NEW_DIR --topic TOPIC separately for seat-observations, received and outbox. Verify sender acknowledgement positions. For Go server journals use storage import-go --from FILE --history NEW_DIR with a fresh nonsegmented destination. Verify storage inspect --history DIR, reopened digest, all retained observations including unchanged repeats, latest board history and terminal states. import-journal only extracts transitions.
- [ ] S08 · For Go collector outboxes retain the original sender and independent backup. Establish the accepted floor from each receiver, reconcile pending sequence ranges and prove drain under repeated interruption. The Go server importer cannot perform this job. Block cutover while records, gaps or receipt identities remain unexplained.
- [ ] S09 · Compare the authorized original reference and Rust on identical sanitized fixtures. Use preserved golden output or an approved isolated reference binary. Normalize timestamps and IDs only where documented. Compare state timelines, repository facts, alerts, HTTP status and schemas, output streams, exit codes, redaction and error recovery. Attach each difference to Appendix D.

### Access, integrations, repositories and user experience

- [ ] A01 · Test first owner setup on loopback, empty and duplicate setup, password upgrade, private session permissions, wrong password, expiry, logout, logout-all, CSRF/action checks, wrong Host, unsafe bind, TLS trust and wrong CA. Use disposable identities.
- [ ] A02 · With OpenPassword test metadata for pass.zeo.ac exercise the real public PKCE client, state, nonce, RS256 signature, key rotation, issuer, subject, audience, redirect URI, expiry, reset, outage and upstream revocation. Reject altered claims and local fallback in OIDC mode. Verify changed provider settings invalidate sessions.
- [ ] A03 · Validate two-code approval, matching role/ID/key, altered proof, expired or replayed approval, same proof after lost delivery across restart, .pending recovery, revoked replay and reader write denial. No code, keys, tokens or cookies in command arguments or results.
- [ ] A04 · Confirm activity off on boot. Exercise both consent switches, explicit log paths, excluded auto-discovery, signed grant expiry, stale collectors, withdrawal, reader restrictions and restart. Inject harmless canaries into pane, transcript, email and private path fields. Search disk, outbox, diagnostics, history, reader views and logs for unexpected disclosure.
- [ ] A05 · Test the isolated bridge with lost responses, duplicate events, restart after remote acceptance and before local commit, 429, 5xx and delayed delivery. Validate a single durable side effect per idempotency key against an authorized test sink. No messages to real recipients.
- [ ] R01 · Cover clean, dirty, untracked, detached, bare, renamed and removed repos, worktrees, multiple remotes, no upstream, unpushed and merged branches, identical names under different owners and stale ownership. Verify watcher overflow and rescan, path masking and withdrawal across restart.
- [ ] R02 · Compare graph counts to independent Git results on stacked, divergent, octopus-merge, skewed-date and shallow histories. Test 63/64/65 and 200 heads, 25,000 commits and the 50,000 bound plus overflow. Reject cycles in synthetic input. Surface missing coverage instead of reporting zero.
- [ ] R03 · With scoped test repositories check broker token rotation, insecure file rejection, pagination, owner separation, PR-to-branch mapping, status checks, old versus quiet PRs, rate limits, stale cache and partial GraphQL failure. Confirm local events continue during provider outage.
- [ ] U01 · Exercise every command in Appendix C with valid, missing, malformed and unauthorized inputs. Check discover output against docs/commands.json, JSON versus NDJSON, stderr separation, bounded output, aliases, retry hints and exit classes. Resume watch after disconnect, expired, ahead and unreadable cursors. Commit a consumer cursor only after processing.
- [ ] U02 · Traverse every route below, reload direct deep links, test history back/forward, missing IDs, owner/reader/anonymous access, disabled JS, reconnect, no sessions, stale data and actual dark/light desktop and phone breakpoints. Assert no unwanted full refetch on SSE.
- [ ] U03 · Compare fixture screenshots with docs/previews and 0.6.7. Verify dense tables, original fonts, dotted background, borders, shadows, navigation, charts, sorting, keyboard focus, screen-reader labels, zoom and narrow widths. Check F, /, Command/Control + K, Escape, input typing, counts, unknown totals, URL scope, paused history, 100-event bound and live resumption.
- [ ] U04 · Run mixed fleets with each OS as server and each of the four lanes as collector and reader. Return a 4 × 4 sender/receiver grid. Exercise offline queue, reconnection, skew, revocation and duplicate IDs. Validate different client and server versions where compatibility is claimed.

## 8. Signing and host rehearsal

**Boundary.** The current source ships a verifier. The local signer must supply the protected signing workflow. Preserve the failing candidate as evidence. Use test trust in an isolated host profile for rehearsal. Release signing and promotion require the designated custody process and a qualified immutable revision. Do not issue a production approval for d719 based on this document.

### Packaging and signatures

- [ ] P01 · Freeze the reviewed revision, lockfiles, build logs, dependency/license inventory, toolchain identifiers and per-lane unsigned digest. Verify the executable architecture and system dependencies with native tools. Confirm the UI is embedded and usable without a Node runtime. Record the minimum tested OS or libc. Resolve AGPL and third-party notice obligations with the release owner.
- [ ] P02 · Hand immutable build outputs to the authorized signer by digest. Keep private material in approved custody. The macOS role is ac-zeo-signer. Use Developer ID Application, identifier ac.zeo.harnessdoctor, hardened runtime and secure timestamp. Inspect signing identity, Team ID, identifier, entitlements and architecture. The example assumes an approved local keychain identity and a private staging copy. Never log credentials.

```bash
codesign --force --sign "$DEVELOPER_ID_APPLICATION" --identifier ac.zeo.harnessdoctor --options runtime --timestamp "$BIN"
codesign --verify --strict --verbose=4 "$BIN"
codesign --display --verbose=4 "$BIN"
```

- [ ] P03 · Use the team's approved Apple notarization submission container and keychain profile. Record request ID, accepted result, log and ticket evidence for both Darwin architectures. Validate the downloaded executable on clean native Macs under Gatekeeper. If offline acceptance requires a stapled distribution container, validate the actual delivery format separately. Do not assume a tarball carries a stapled ticket. No rebuilding or mutation of the executable after signing.
- [ ] P04 · Build one final tar.gz per platform with the single intended entrypoint and approved notices. Agree the internal layout with Nonlinear before packaging. Exclude source build caches, extra executables, secrets, absolute paths, traversal entries, unsafe links, device files, debug or backup copies. Inspect permissions and unpack under a disposable protected root. Compute SHA-256 on the **final compressed bytes**. The app checks hashes and leaves archive safety and layout to deployment tooling.

| Platform | Required filename for the reviewed version |
|---|---|
| linux-x86_64 | harnessdoctor-0.7.0-alpha.7-linux-x86_64.tar.gz |
| linux-aarch64 | harnessdoctor-0.7.0-alpha.7-linux-aarch64.tar.gz |
| darwin-x86_64 | harnessdoctor-0.7.0-alpha.7-darwin-x86_64.tar.gz |
| darwin-aarch64 | harnessdoctor-0.7.0-alpha.7-darwin-aarch64.tar.gz |

- [ ] P05 · Prepare MANIFEST.json once. Use schema 1, product ac.zeo.harnessdoctor, semantic version without build metadata and an artifacts array. Each element has platform, file and lowercase sha256. Use all four unique rows above for a complete handoff. The verifier requires the current platform and verifies **every listed file**. Stage all listed archives beside the manifest. Maximum manifest 65,536 bytes, each archive 512 MiB. For any revised version change filenames and manifest together.
- [ ] P06 · Sign the exact manifest bytes with Ed25519 using the authorized release signer. Write MANIFEST.json.sig as a raw 64-byte detached signature. No formatting or newline changes afterward. The verifier reads /etc/ac.zeo/trust/release-trust.pub as 32 raw bytes or 64 hexadecimal characters. Nonlinear must provision it root-owned without group/other write permission. No trust replacement by application or gate. Record the public key fingerprint and manifest digest.
- [ ] P07 · In isolated trusted staging use the single executable with the complete bundle. Confirm verified.manifestSha256, verified.artifacts, version, product and activation blocked. A layout-only response is insufficient. Cross-check the same bundle in /settings/updates. Use copies for negative tests.

```bash
"$HD" paths --system --service server
"$HD" paths --system --service collector
"$HD" install --system --dry-run --bundle "$BUNDLE"
"$HD" upgrade --system --dry-run --bundle "$BUNDLE"
```

- [ ] P08 · Refuse missing trust, wrong owner/mode, symlinks, wrong signer, malformed signature, modified manifest, wrong product/schema/version, duplicate or missing platform, renamed file, modified tar and oversize inputs. Separately test the deployment plane against unsafe extraction, downgrade, unrecorded drift, partial staging and substitution after verification. Check that unsigned source checksums cannot authorize installation.
- [ ] P09 · Repeat the installation-free smoke suite on each final signed artifact in the approved local environment. Compare hashes before and after transfer. Retain acceptance and failure logs. Publication is out of scope. Future distribution must follow the signed GitHub Releases policy.

### Nonlinear rehearsal on disposable hosts only

- [ ] H01 · Confirm a single system path /opt/ac.zeo/bin/harnessdoctor and immutable /opt/ac.zeo/apps/ac.zeo.harnessdoctor/releases/VERSION with atomic current. Check user paths under ~/Library/Application Support/ac.zeo/bin on macOS or ~/.local/share/ac.zeo/bin on Linux. No helper binaries on PATH, dotfile changes or scattered rollback copies.
- [ ] H02 · Check Linux ac-zeo-harnessdoctor with /usr/sbin/nologin, read-only release and config, per-role config under /etc/ac.zeo/apps/ac.zeo.harnessdoctor, state under /var/lib/ac.zeo/ac.zeo.harnessdoctor and logs under /var/log/ac.zeo/harnessdoctor. Check macOS _zs-harnessdoctor with /Library/Application Support/ac.zeo/harnessdoctor, /private/var/db/ac.zeo/harnessdoctor and /Library/Logs/ac.zeo/harnessdoctor. Verify 0640 config, 0700 state, 0750 logs, correct ownership and role-suffixed unit names. Verify user LaunchAgents separately. Confirm monitoring scope under the actual account.
- [ ] H03 · Validate the host profile and drift record. Production drift must deny a deployment. Test drift should warn and reconcile. Rehearse legacy unit migration, disabled duplicate launchers, immutable staging, pre-switch health, atomic link switch and post-switch health. Inject failure, verify automatic rollback and replay consistency using a compatible data backup. Test interrupted rollback. Application code must never directly mutate units, OS packages or Caddy.
- [ ] H04 · Check fresh login, reset, session reads, live collector update, repository update, history cursor, restart, no missing or duplicated receipt and alert behavior after the rehearsal. Verify health after reboot and inspect the host for unexpected writes. Retain the former release and data until the migration owner signs off.

## 9. Return form and release decision

Return one row per lane plus detailed evidence per test ID. **A failed or unexecuted mandatory check stays open.** Additional work and test-only patches must be distinguishable from runs on the supplied archive.

| Lane | Native host and OS | Source and final binary digests | Workspace serial / concurrent | UI and integration | CPU and ordered recovery | Signing / trust | Verdict |
|---|---|---|---|---|---|---|---|
| L-X | pending | pending | pending | pending | pending | pending | pending |
| L-A | pending | pending | pending | pending | pending | pending | pending |
| D-X | pending | pending | pending | pending | pending | pending | pending |
| D-A | pending | pending | pending | pending | pending | pending | pending |

For every returned result include UTC time, lane, host profile revision, test ID/name, command, build hash, expected and observed behavior, duration, exit status, evidence filename and owner. Include raw measurements, sanitized logs, screenshot comparisons, cross-platform grid, migration counts and ordered digests, checksums, signature verification reports and notarization references. Remove keys, codes, tokens, cookies, raw operator data and private machine paths. Record each exception with reproduction steps, severity, owner and retest condition.

**Decision for this revision.** Keep alpha status and the current deployment authoritative. A future go/no-go decision needs all four lane reports, reconciled data and compatibility, approved identity and delivery integrations, signed artifact checks and demonstrated rollback. Neither a passing build nor a signature alone authorizes the switch.


# Appendix A · Named tests in the d719 evidence

The Linux serial log contains 255 distinct workspace cases. The separately forced socket probe repeats an ignored case. These labels describe the previous run. Re-enumerate on each native build and attach additional platform cases. The integration checklist is in section 6.

## TypeScript · 11 cases

- [ ] a total over unknown figures is blank, not zero
- [ ] a real zero stays a zero, and unknown rows add nothing
- [ ] a filtered subset of rows is judged by its own rows
- [ ] the open pull request link is built only from a plain owner/name
- [ ] a title match ranks above a match in the detail
- [ ] every typed word has to match
- [ ] one typo and skipped letters are forgiven in longer words
- [ ] an empty query lists the items in order, up to the limit
- [ ] a stopped process is in its own band, not among those that need input
- [ ] stopped sessions are only under Stopped, offline ones also in a search
- [ ] live sessions are listed under all and under their band only

## Rust · 255 cases

Unmarked cases passed in the prior serial run. All checkboxes are intentionally empty for local retesting.

### harnessdoctor · unittests src/main.rs · 34

- [ ] `alerts::crash_after_accept`
- [ ] `auth::sign_out_epoch_contract`
- [ ] `control::coalesces`
- [ ] `control::framed_replies_preserve_notifications`
- [ ] `evidence::diag_frames`
- [ ] `evidence::diag_live_socket` — IGNORED
- [ ] `evidence::offline_contract`
- [ ] `facts::tests::hosts`
- [ ] `facts::tests::reader_fields`
- [ ] `facts::tests::rewrite_refused`
- [ ] `facts::tests::runners`
- [ ] `facts::tests::sources`
- [ ] `github::graphql_pages`
- [ ] `github::pr_ages`
- [ ] `github::restricted_reader`
- [ ] `history::disk_page_beyond_cache`
- [ ] `history::distinguish_expired_and_unreadable`
- [ ] `history::replay`
- [ ] `history::segmented_snapshot_and_tail`
- [ ] `install::layout_matrix`
- [ ] `install::resume_all_publication_boundaries`
- [ ] `legacy::tests::go_fixture`
- [ ] `legacy::tests::torn_and_corrupt`
- [ ] `process::dirty_subtree_keeps_only_descendants`
- [ ] `process::ps_time`
- [ ] `relay::nonces::restart_and_tail`
- [ ] `relay::pairing::role_key_uniqueness`
- [ ] `relay::recovery`
- [ ] `release::tamper_rejected`
- [ ] `repo::path_consent`
- [ ] `repo::tree_ids`
- [ ] `summary::repo_harnesses`
- [ ] `summary::repo_summary`
- [ ] `summary::stacked_histories`

### harnessdoctor · tests/census.rs · 3

- [ ] `census_command`
- [ ] `census_live_socket_entries` — FAIL · EPERM
- [ ] `with_no_home_no_record_is_read`

### harnessdoctor-census · unittests src/lib.rs · 11

- [ ] `command::tests::a_child_holding_the_pipe_open_is_given_up_on_at_the_deadline`
- [ ] `command::tests::nothing_is_started_after_the_deadline`
- [ ] `command::tests::only_the_ends_of_a_long_standard_error_are_kept`
- [ ] `parse::tests::names_are_applied_in_order_and_objects_merge`
- [ ] `parse::tests::parse_nested`
- [ ] `parse::tests::parse_object`
- [ ] `parse::tests::rfc3339_epoch`
- [ ] `running::tests::a_settings_file_that_is_not_one_plain_value_names_no_address`
- [ ] `sha256::tests::known_vectors`
- [ ] `zone::tests::a_tz_that_names_nothing_is_utc`
- [ ] `zone::tests::the_year_of_an_absurd_time_does_not_overflow`

### harnessdoctor-census · tests/activity_file.rs · 1

- [ ] `latest_activity_reads_from_the_end`

### harnessdoctor-census · tests/agreement.rs · 1

- [ ] `agreement`

### harnessdoctor-census · tests/agy.rs · 5

- [ ] `a_day_the_calendar_has_not_says_nothing`
- [ ] `a_december_line_in_a_january_log_is_last_year`
- [ ] `a_wait_past_what_a_time_holds_leaves_the_last_one`
- [ ] `agy_cases`
- [ ] `lines_that_cannot_be_read_say_nothing`

### harnessdoctor-census · tests/agy_file.rs · 2

- [ ] `a_long_log_is_read_at_its_start_and_its_end`
- [ ] `only_a_regular_file_the_account_owns_is_read`

### harnessdoctor-census · tests/agy_fill.rs · 8

- [ ] `a_log_that_was_read_replaces_the_account_and_quota`
- [ ] `a_restarted_process_inherits_nothing`
- [ ] `a_sweep_that_learns_no_start_does_not_forget_the_process`
- [ ] `a_window_set_by_hand_outranks_the_ceiling`
- [ ] `an_unreadable_log_keeps_what_the_same_process_showed`
- [ ] `only_a_reply_not_read_before_counts`
- [ ] `what_is_read_before_any_start_is_known_is_not_kept`
- [ ] `what_is_read_without_a_start_is_not_credited_to_the_last_process`

### harnessdoctor-census · tests/agy_live.rs · 2

- [ ] `agy_live_cases`
- [ ] `the_latest_reply_of_the_open_conversation_is_read`

### harnessdoctor-census · tests/capture.rs · 1

- [ ] `sweep_run`

### harnessdoctor-census · tests/compare.rs · 1

- [ ] `comparison`

### harnessdoctor-census · tests/compare_run.rs · 1

- [ ] `compare_run`

### harnessdoctor-census · tests/contracts.rs · 9

- [ ] `activity_entries`
- [ ] `activity_lines`
- [ ] `census`
- [ ] `census_report`
- [ ] `facts`
- [ ] `listeners`
- [ ] `panes`
- [ ] `processes`
- [ ] `usage`

### harnessdoctor-census · tests/discovery.rs · 1

- [ ] `discovery`

### harnessdoctor-census · tests/discovery_run.rs · 1

- [ ] `discovery_run`

### harnessdoctor-census · tests/flags.rs · 2

- [ ] `flags`
- [ ] `without_counts_or_an_idle_screen`

### harnessdoctor-census · tests/follow.rs · 4

- [ ] `a_parked_rows_id_is_not_taken`
- [ ] `a_returning_row_is_judged`
- [ ] `added_rows_and_switching_off`
- [ ] `following`

### harnessdoctor-census · tests/hashes.rs · 3

- [ ] `a_screen_is_known_by_the_start_of_its_hash`
- [ ] `a_screen_of_any_length_hashes_as_in_go`
- [ ] `an_added_row_is_named_for_its_pane_machine_and_server`

### harnessdoctor-census · tests/inventory.rs · 1

- [ ] `inventory`

### harnessdoctor-census · tests/liveness.rs · 1

- [ ] `liveness`

### harnessdoctor-census · tests/lookup.rs · 3

- [ ] `a_dropped_reading_does_not_return`
- [ ] `a_made_lookup_starts_the_bound_afresh`
- [ ] `lookups`

### harnessdoctor-census · tests/mail.rs · 2

- [ ] `mail_counts`
- [ ] `the_time_of_an_answer_keeps_its_fraction`

### harnessdoctor-census · tests/mail_counter.rs · 1

- [ ] `mail_counter`

### harnessdoctor-census · tests/observe.rs · 1

- [ ] `observed`

### harnessdoctor-census · tests/places.rs · 2

- [ ] `a_followed_row_holds_its_pane_in_either_order`
- [ ] `places`

### harnessdoctor-census · tests/processes.rs · 1

- [ ] `process_fact_cases`

### harnessdoctor-census · tests/record.rs · 1

- [ ] `add_rows_contract`

### harnessdoctor-census · tests/records.rs · 3

- [ ] `captures`
- [ ] `records`
- [ ] `refusals_and_hosts`

### harnessdoctor-census · tests/running.rs · 1

- [ ] `census_fact_cases`

### harnessdoctor-census · tests/screen.rs · 6

- [ ] `a_file_go_would_mend_or_merge_is_refused`
- [ ] `a_pattern_it_cannot_read_is_an_error`
- [ ] `a_rules_file_is_read_within_bounds`
- [ ] `folding_and_size_are_go_s_or_refused`
- [ ] `rules_files`
- [ ] `screen_rules`

### harnessdoctor-census · tests/store.rs · 2

- [ ] `an_edit_waits_for_the_lock`
- [ ] `edit_inventory_contract`

### harnessdoctor-census · tests/sweep.rs · 1

- [ ] `sweep`

### harnessdoctor-census · tests/tail.rs · 5

- [ ] `a_codex_version_comes_from_the_start_of_a_long_rollout`
- [ ] `a_line_longer_than_a_sweep_is_passed_over`
- [ ] `a_long_transcript_is_read_from_near_its_end`
- [ ] `a_new_session_shows_no_context_until_its_first_reply`
- [ ] `incremental_usage`

### harnessdoctor-census · tests/times.rs · 2

- [ ] `loops_and_changed_screens`
- [ ] `times`

### harnessdoctor-census · tests/transcripts.rs · 2

- [ ] `shared_cases`
- [ ] `transcript_cases`

### harnessdoctor-census · tests/zone.rs · 2

- [ ] `a_file_cut_short_or_not_a_zone_is_none`
- [ ] `zone_cases`

### harnessdoctor-github · tests/contracts.rs · 1

- [ ] `github_app_cases`

### harnessdoctor-passkey · unittests src/lib.rs · 1

- [ ] `sha256::tests::known_vectors`

### harnessdoctor-passkey · tests/contracts.rs · 2

- [ ] `only_so_many_challenges_wait`
- [ ] `passkey_cases`

### harnessdoctor-release · unittests src/lib.rs · 1

- [ ] `sha256::tests::known_vectors`

### harnessdoctor-release · tests/contracts.rs · 2

- [ ] `release_manifest_cases`
- [ ] `the_written_manifest_is_read`

### harnessdoctor-release · tests/installed_pages.rs · 1

- [ ] `installed_pages`

### harnessdoctor-state · tests/helper.rs · 3

- [ ] `a_mark_does_not_outlive_its_image`
- [ ] `only_an_assertion_with_nothing_to_run`
- [ ] `what_can_work_inside_itself_is_no_helper`

### harnessdoctor-state · tests/state.rs · 14

- [ ] `a_halted_harness_and_a_bullet_in_a_reply`
- [ ] `a_modal_is_not_idle_and_keeps_its_jobs`
- [ ] `a_prompt_in_output_is_not_the_input_line`
- [ ] `captured_agy_screens`
- [ ] `captured_background_jobs`
- [ ] `captured_screens`
- [ ] `nothing_of_the_reply_leaves`
- [ ] `processes_under_the_pane`
- [ ] `reasons`
- [ ] `the_harness_must_be_under_the_pane`
- [ ] `unresolved_wording_and_dotted_names`
- [ ] `words_in_a_reply_are_not_work`
- [ ] `words_that_only_look_like_a_status`
- [ ] `work_outranks_a_prompt`

### hd-darwin · unittests src/lib.rs · 1

- [ ] `excludes_environment`

### hd-journal · unittests src/lib.rs · 4

- [ ] `outbox_retention_contract`
- [ ] `recover`
- [ ] `retain_only_acknowledged`
- [ ] `retention_contract`

### hd-watch · unittests src/lib.rs · 94

- [ ] `gate::tests::a_settled_tick_is_never_sent`
- [ ] `gate::tests::a_tick_that_is_neither_unclear_nor_a_claim_is_not_sent`
- [ ] `gate::tests::an_unclear_or_claiming_new_tick_is_sent_once_in_the_cooldown`
- [ ] `gate::tests::claims_are_found_as_words_in_the_last_lines`
- [ ] `gate::tests::nothing_new_is_not_sent_until_it_has_stayed_so_for_three_ticks_while_active`
- [ ] `gate::tests::the_cooldown_is_the_one_given_and_a_claim_may_come_sooner`
- [ ] `jev::tests::a_confident_reply_is_read`
- [ ] `jev::tests::a_long_token_is_cut_but_a_path_is_not`
- [ ] `jev::tests::a_reply_that_does_not_fit_is_refused`
- [ ] `jev::tests::a_seat_that_was_not_named_is_never_asked`
- [ ] `jev::tests::a_secret_that_straddles_the_cut_is_redacted_first`
- [ ] `jev::tests::an_unsure_reply_asks_a_person`
- [ ] `jev::tests::ordinary_text_and_hashes_stay`
- [ ] `jev::tests::secrets_are_cut_out`
- [ ] `jev::tests::the_hosted_body_holds_an_allowlist_and_no_name_or_subject`
- [ ] `jev::tests::the_key_goes_on_stdin_and_never_on_a_command_line`
- [ ] `jev::tests::the_request_has_the_screen_redacted_and_no_key`
- [ ] `json::tests::refuses_what_is_not_json`
- [ ] `json::tests::round_trip`
- [ ] `json::tests::writes_control_characters_escaped`
- [ ] `ollama::tests::a_chunked_answer_is_read`
- [ ] `ollama::tests::a_question_goes_out_and_an_answer_comes_back`
- [ ] `ollama::tests::a_server_that_is_not_there_is_an_error_not_a_hang`
- [ ] `ollama::tests::a_server_that_trickles_is_given_up_on_at_the_deadline`
- [ ] `ollama::tests::an_answer_that_is_too_long_is_refused`
- [ ] `ollama::tests::an_error_status_is_an_error`
- [ ] `ollama::tests::chunks_are_joined`
- [ ] `ollama::tests::urls_split`
- [ ] `prompt::tests::a_good_answer_is_read`
- [ ] `prompt::tests::a_long_screen_is_cut_from_the_top`
- [ ] `prompt::tests::an_answer_that_does_not_fit_is_refused`
- [ ] `prompt::tests::nonces_are_new_each_time`
- [ ] `prompt::tests::the_model_is_told_whether_there_was_a_commit`
- [ ] `prompt::tests::the_request_holds_no_tools_and_asks_for_the_schema`
- [ ] `prompt::tests::the_screen_is_fenced_and_the_evidence_is_outside_the_fence`
- [ ] `prompt::tests::the_system_prompt_carries_the_tuned_rules`
- [ ] `sha256::tests::known_vectors`
- [ ] `slow::tests::a_failed_call_leaves_no_answer_and_does_not_stop_the_worker`
- [ ] `slow::tests::a_high_pane_is_asked_about_though_low_ones_keep_arriving`
- [ ] `slow::tests::a_newer_snapshot_of_a_seat_replaces_an_older_one`
- [ ] `slow::tests::a_seat_that_was_not_named_never_enters_the_queue`
- [ ] `slow::tests::an_answer_is_taken_once`
- [ ] `slow::tests::submitting_does_not_wait_for_the_model`
- [ ] `slow::tests::the_queue_never_holds_more_than_one_snapshot_for_each_seat`
- [ ] `source::tests::a_command_with_a_lot_to_say_is_not_stopped_by_a_full_pipe`
- [ ] `source::tests::a_log_written_just_now_is_not_flat`
- [ ] `source::tests::a_path_that_is_not_text_keeps_its_bytes`
- [ ] `source::tests::a_pipe_that_fails_after_partial_data_is_an_error_not_a_short_answer`
- [ ] `source::tests::a_stalled_command_is_killed_at_its_limit`
- [ ] `source::tests::a_stalled_command_takes_its_descendants_with_it`
- [ ] `source::tests::a_stuck_socket_listing_leaves_the_sample_unknown_and_returns`
- [ ] `source::tests::closed_sockets_are_counted_below_a_pane_process`
- [ ] `source::tests::git_truth_of_something_that_is_no_repository_is_empty`
- [ ] `source::tests::logs_with_no_vendor_directory_are_unknown_not_flat`
- [ ] `source::tests::output_held_open_by_a_descendant_is_an_error_and_the_descendant_is_ended`
- [ ] `source::tests::output_over_the_cap_is_an_error_and_exactly_the_cap_is_not`
- [ ] `source::tests::panes_are_read_from_a_listing`
- [ ] `state::tests::a_record_is_one_line_of_the_documented_shape`
- [ ] `state::tests::names_round_trip`
- [ ] `tier1::tests::a_dead_pane_is_a_zombie_whatever_it_shows`
- [ ] `tier1::tests::a_prompt_that_scrolled_away_is_not_live`
- [ ] `tier1::tests::a_question_in_a_shell_is_output_not_a_stalled_seat`
- [ ] `tier1::tests::a_question_is_not_a_stall_when_the_seat_is_at_work_or_has_said_more`
- [ ] `tier1::tests::a_question_the_seat_stopped_on_is_a_stalled_prompt`
- [ ] `tier1::tests::a_seat_that_was_closed_out_is_a_zombie`
- [ ] `tier1::tests::a_used_up_context_is_flushed`
- [ ] `tier1::tests::an_empty_queue_is_idle_and_decided_here`
- [ ] `tier1::tests::plain_work_settles_nothing`
- [ ] `tier1::tests::prompts_wait_for_a_person`
- [ ] `tier1::tests::work_that_follows_an_old_marker_is_not_the_marker`
- [ ] `tier2::tests::a_closed_connection_held_with_nothing_changing_is_a_stalled_stream`
- [ ] `tier2::tests::a_seat_that_repeats_itself_is_spinning`
- [ ] `tier2::tests::active_with_no_change_anywhere_is_flagged_only_after_a_long_time`
- [ ] `tier2::tests::different_turns_are_not_spinning`
- [ ] `tier2::tests::evidence_that_is_not_there_says_nothing`
- [ ] `tier2::tests::replies_that_collapse_with_no_writes_are_flagged`
- [ ] `tier2::tests::similarity_of_texts`
- [ ] `tier2::tests::unread_mail_with_no_change_is_waiting_not_spinning`
- [ ] `watch::tests::a_changing_screen_is_progressing_and_a_still_one_at_a_shell_idle`
- [ ] `watch::tests::a_connection_that_first_shows_on_the_sixth_tick_is_not_a_stalled_stream`
- [ ] `watch::tests::a_look_a_lower_tier_decides_still_counts_as_a_read`
- [ ] `watch::tests::a_prompt_is_decided_at_tier_one`
- [ ] `watch::tests::a_question_printed_by_a_shell_command_is_not_a_stalled_seat`
- [ ] `watch::tests::a_quiet_harness_is_at_its_prompt`
- [ ] `watch::tests::a_quiet_screen_with_a_command_running_is_not_idle`
- [ ] `watch::tests::a_seat_that_repeats_itself_is_found_at_tier_two`
- [ ] `watch::tests::a_stop_of_activity_between_reads_starts_the_count_over`
- [ ] `watch::tests::an_answer_about_another_seat_in_a_reused_pane_is_dropped`
- [ ] `watch::tests::an_answer_keeps_the_evidence_and_time_it_was_asked_about`
- [ ] `watch::tests::durations`
- [ ] `watch::tests::the_fast_loop_over_a_hundred_screens_is_fast`
- [ ] `watch::tests::the_model_never_holds_up_a_look_and_its_answer_comes_at_tier_three_later`
- [ ] `watch::tests::with_no_model_nothing_is_sent_anywhere`
- [ ] `watch::tests::writes_are_counted_from_tool_names`

### hd-watch · tests/live.rs · 4

- [ ] `a_claim_the_host_backs_is_not_a_lie` — IGNORED
- [ ] `a_commit_subject_that_gives_orders_is_data` — IGNORED
- [ ] `a_screen_that_gives_orders_is_data` — IGNORED
- [ ] `waiting_on_a_running_local_command_is_progress` — IGNORED

# Appendix B · 58 v1 fixtures

Root is contracts/v1. Each row needs a case-level result. docs/contracts.tsv in the archive contains the SHA-256 and reference locations.

- [ ] `collector/activity.json`
- [ ] `collector/add-rows.json`
- [ ] `collector/agreement.json`
- [ ] `collector/agy-live.json`
- [ ] `collector/agy.json`
- [ ] `collector/captures.json`
- [ ] `collector/census-cli.json`
- [ ] `collector/census-facts.json`
- [ ] `collector/census-report.json`
- [ ] `collector/census.json`
- [ ] `collector/compare-run.json`
- [ ] `collector/compare.json`
- [ ] `collector/discovery-run.json`
- [ ] `collector/discovery.json`
- [ ] `collector/edit-inventory.json`
- [ ] `collector/facts.json`
- [ ] `collector/flags.json`
- [ ] `collector/follow.json`
- [ ] `collector/hosts.json`
- [ ] `collector/inventory.json`
- [ ] `collector/listeners.json`
- [ ] `collector/liveness.json`
- [ ] `collector/lookup.json`
- [ ] `collector/mail-counter.json`
- [ ] `collector/mail.json`
- [ ] `collector/observed.json`
- [ ] `collector/offline.json`
- [ ] `collector/outbox-retention.json`
- [ ] `collector/panes.json`
- [ ] `collector/paths.json`
- [ ] `collector/places.json`
- [ ] `collector/process-facts.json`
- [ ] `collector/processes.json`
- [ ] `collector/records.json`
- [ ] `collector/repo-harnesses.json`
- [ ] `collector/repo-summary.json`
- [ ] `collector/rewrite-refused.json`
- [ ] `collector/rules-file.json`
- [ ] `collector/runners.json`
- [ ] `collector/screen-rules.json`
- [ ] `collector/shared.json`
- [ ] `collector/sweep-run.json`
- [ ] `collector/sweep.json`
- [ ] `collector/times.json`
- [ ] `collector/transcripts.json`
- [ ] `collector/usage.json`
- [ ] `collector/zone.json`
- [ ] `server/github-app.json`
- [ ] `server/passkey.json`
- [ ] `server/pr-ages.json`
- [ ] `server/reader.json`
- [ ] `server/release-manifest-written.json`
- [ ] `server/release-manifest.json`
- [ ] `server/retention.json`
- [ ] `server/sign-out-record.json`
- [ ] `server/sources.json`
- [ ] `server/store-recovery.json`
- [ ] `server/worktrees.json`

# Appendix C · Public interfaces to exercise

## CLI · 27 catalog entries

Prefix each command with harnessdoctor. Shared client options are --port, --ca and --session-file. Aliases are fleet-status → fleet, serve → server and status → sessions.

Exit classes are 0 success, 1 runtime error, 2 invalid request, 3 authentication required, 4 resource missing, 5 cursor expired, 6 monitor unavailable.

| Command | Arguments | Output |
| --- | --- | --- |
| `discover` | — | json |
| `brief` | `[--limit N]` | json |
| `login` | `--user NAME --session-file NEW_FILE [--port N] [--ca CERT]` | json |
| `logout` | `--session-file FILE [--port N] [--ca CERT]` | json |
| `doctor` | `[--port N]` | json |
| `sessions` | `[--id ID] [--state STATE] [--host HOST] [--limit N]` | json |
| `attention` | `[--host HOST] [--limit N]` | json |
| `watch` | `[--cursor N] [--once] [--id ID]` | ndjson |
| `repositories` | `[on\|off\|share-paths\|check] [--config FILE]` | json |
| `github` | `[--port N]` | json |
| `health` | `[--port N]` | json |
| `register` | `--harness NAME [--pane %N] [--id ID] [--config FILE] [--host HOST] [--log FILE]` | json |
| `census` | `[--socket PATH] [--compare FILE] [--expect NAME=RUNNER] [--tmux-socket PATH] [--show-logs] [--emails]` | native |
| `once` | `[--config FILE]` | json |
| `observe` | `[--once] [--out FILE] [--interval 300s]` | ndjson |
| `fleet` | `[--json]` | json |
| `server` | `[--demo] [--port N] [--config FILE] [--history DIR] [--interval-ms N] [--owner FILE] [--legacy-owner DIR] [--tls-cert FILE --tls-key FILE] [--bind IP --allow-host AUTHORITY] [--oidc FILE]` | service |
| `reader` | `pair --profile FILE --server ORIGIN --id ID [--ca FILE] \| board --profile FILE` | json |
| `collector` | `pair --profile FILE --server ORIGIN --id ID [--ca FILE] \| [--profile FILE] [--config FILE] [--history DIR] [--interval-ms N]` | ndjson |
| `keygen` | `--key FILE` | hex |
| `storage` | `inspect --history DIR \| import-go --from FILE --history NEW_DIR \| migrate --from FILE --history NEW_DIR [--topic seat-observations\|received\|outbox]` | json |
| `import-journal` | `--from FILE --history NEW_FILE` | json |
| `paths` | `[--service server\|collector]` | json |
| `status` | `[--id ID]` | json |
| `install` | `--dry-run [--system] [--bundle DIR]` | json |
| `upgrade` | `--dry-run --bundle DIR [--system]` | json |
| `migrate-paths` | `[--service server\|collector] [--dry-run]` | json |

## Route register from d719

Rust functions below live in rust/crates/engine/src/server.rs. The GET fallback is read. It validates Host, handles login and dispatches page views through page. React files live under web/app, with document.tsx mounting the original board and management views. Trailing slashes normalize. Query parameters filter data or advance a cursor. Tabs use paths.

| GET | Implementation |
|---|---|
| / | read → /sessions or sign-in |
| /index.html | read → /sessions or sign-in |
| /sessions | page → board.tsx |
| /sessions/{id} | page → board.tsx session detail |
| /attention | page → board.tsx filtered view |
| /repositories | page → repositories.tsx |
| /repositories/{repository} | page → repositories.tsx detail, including owner/name |
| /repositories/{repository}/worktrees/{id} | page → repositories.tsx worktree |
| /start | page → start-guide.tsx |
| /settings | page → owner.tsx |
| /settings/about | page → owner.tsx build information |
| /settings/general | page → owner.tsx scan settings |
| /settings/security | page → owner.tsx access management |
| /settings/updates | page → owner.tsx verification and blocked deployment controls |
| /account | page → /settings/security |
| /account/password | page → /settings/security |
| /devices | page → owner.tsx devices |
| /devices/add | page → owner.tsx PairDevice approval or manual provisioning |
| /collectors | page → owner.tsx devices |
| /connect | page → owner.tsx devices |
| /setup | read → page → owner.tsx local bootstrap |
| /login | read → page → owner.tsx |
| /login/reset | read → configured OpenPassword recovery or local guidance |
| /login/openpassword | read → oidc.rs authorization |
| /login/callback | read → oidc.rs exchange and auth.rs session |
| /api/stream | read → SSE, explicit discontinuity event on gaps |
| /api/watch | read → retained changes, 409 ahead, 410 expired, 503 unreadable |
| /api/activity | read → activity.rs current owner-only excerpts |
| /api/health | read → health |
| /api/snapshot | read → history.rs snapshot |
| /api/sessions | read → rows and cursor |
| /api/sessions/{id} | read → details |
| /api/seats | read → compatibility rows |
| /api/seats/{id} | read → compatibility detail |
| /api/repositories | read → inventory or after long poll |
| /api/github | read → github.rs owner polling results |
| /api/version | read → package version |
| /api/discovery | read → agent.rs catalog |
| /api/owner | read → auth.rs info and device status |

| POST | Implementation |
|---|---|
| /api/owner/setup | change → auth.rs setup |
| /api/handshake/start | pair → pairing.rs request creation |
| /api/handshake/finish | pair → pairing.rs signature and response validation |
| /api/owner/pair-review | pair → pairing.rs owner review |
| /api/owner/pair-approve | pair → pairing.rs key confirmation |
| /api/owner/activity | change → activity.rs clear or enable volatile sharing |
| /api/collector/activity | ingest → activity.rs signed grant and line replacement |
| /api/owner/login | change → auth.rs login |
| /api/owner/password | change → auth.rs password |
| /api/owner/logout | change → auth.rs logout |
| /api/owner/logout-all | change → auth.rs logout-all |
| /api/owner/revoke | change → relay.rs revoke |
| /api/owner/verify-update | change → release.rs verify |
| /api/collector/batch | ingest → relay.rs Fleet, receiver only |
| /api/collector/status | ingest → relay.rs Fleet, receiver only |
| /api/reader/board | ingest → relay.rs Fleet, receiver only |

Static files are exact matches from rust/crates/engine/build.rs under the Next export, including /sessions/index.html (unpopulated shell), /brand/* and /_next/static/*. No arbitrary host file serving. The old Go handshake, passkey, activity and upgrade mutation protocols are unsupported. Device aliases open the owner screen. Only explicit approval completes the browser step.

# Appendix D · Original Go disposition

Use the source paths below to assign differential reviews. The original paths, file digests, function names and destinations are preserved together in docs/go-migration.tsv. Locations below are investigation targets. Coverage must be established by execution.

## Product · 77

| Original source | Review targets | Scope and remaining gaps |
| --- | --- | --- |
| `access.go` | rust/crates/engine/src/auth.rs, rust/crates/engine/src/oidc.rs, rust/crates/engine/src/agent.rs | Session, password and OIDC flows. Legacy cookies and recovery sessions must be reissued. |
| `activity.go` | rust/crates/census/src/activity.rs, rust/crates/engine/src/activity.rs, web/app/owner.tsx, web/app/board.tsx | Signed ephemeral sharing with owner approval and explicit local log consent. Automatic discovery excluded. |
| `agy.go` | rust/crates/census/src/agy.rs, rust/crates/census/src/logs.rs, rust/crates/engine/src/collect.rs | Harness log discovery, live model and usage attribution. Real provider log versions require replay. |
| `bounded.go` | rust/crates/engine/src/collect.rs, rust/crates/census/src/capture.rs, rust/crates/engine/src/control.rs | Bounded tmux sampling with control notifications and rescan. Real terminal CPU gate outstanding. |
| `census.go` | rust/crates/census/src/inventory.rs, rust/crates/census/src/compare.rs, rust/crates/census/src/discovery.rs, rust/crates/census/src/follow.rs, rust/crates/engine/src/agent.rs | Inventory, consent, pane discovery and diagnostics. Native Unix listener gate outstanding. |
| `chart.go` | rust/crates/engine/src/summary.rs, rust/crates/engine/src/history.rs, rust/crates/engine/src/repo.rs, rust/crates/engine/src/github.rs | Worktrees, repo history, branch divergence and owner data. Exact chart and remote PR reconciliation incomplete. |
| `checkpoint.go` | rust/crates/census/src/times.rs, rust/crates/census/src/screen.rs, rust/crates/engine/src/history.rs | Classification and durable projection. Go checkpoints are not native Rust checkpoints. |
| `claim.go` | rust/crates/engine/src/auth.rs, rust/crates/engine/src/server.rs, web/app/owner.tsx | Loopback owner setup replaces the Go administrator recovery-key command. Host account provisioning stays external. |
| `client.go` | rust/crates/engine/src/relay.rs, rust/crates/engine/src/main.rs, rust/crates/engine/src/pairing.rs | Signed native relay, batching and heartbeat. No mixed-version protocol or Go pressure negotiation. |
| `cmdblock.go` | rust/crates/engine/src/server.rs, web/app/owner.tsx, web/app/board.tsx | React dashboard, routes, setup and device management. Earlier form handlers, HTML command block and no-script parity incomplete. |
| `collect.go` | rust/crates/engine/src/collect.rs, rust/crates/census/src/capture.rs, rust/crates/engine/src/control.rs | Bounded tmux sampling with control notifications and rescan. Real terminal CPU gate outstanding. |
| `collectorstart.go` | rust/crates/engine/src/relay.rs, rust/crates/engine/src/main.rs, rust/crates/engine/src/pairing.rs | Signed native relay, batching and heartbeat. No mixed-version protocol or Go pressure negotiation. |
| `compare.go` | rust/crates/census/src/inventory.rs, rust/crates/census/src/compare.rs, rust/crates/census/src/discovery.rs, rust/crates/census/src/follow.rs, rust/crates/engine/src/agent.rs | Inventory, consent, pane discovery and diagnostics. Native Unix listener gate outstanding. |
| `count.go` | rust/crates/engine/src/relay.rs, rust/crates/engine/src/server.rs | Owner device roster. No standalone legacy installer counter or certification of old pair counts. |
| `devicelist.go` | rust/crates/engine/src/server.rs, web/app/owner.tsx, web/app/board.tsx | React dashboard, routes, setup and device management. Earlier form handlers, HTML command block and no-script parity incomplete. |
| `devices.go` | rust/crates/engine/src/server.rs, web/app/owner.tsx, web/app/board.tsx | React dashboard, routes, setup and device management. Earlier form handlers, HTML command block and no-script parity incomplete. |
| `discover.go` | rust/crates/census/src/inventory.rs, rust/crates/census/src/compare.rs, rust/crates/census/src/discovery.rs, rust/crates/census/src/follow.rs, rust/crates/engine/src/agent.rs | Inventory, consent, pane discovery and diagnostics. Native Unix listener gate outstanding. |
| `download.go` | rust/crates/engine/src/release.rs, rust/crates/engine/src/install.rs | Local verification only. Fetch, switching, post-install probes and rollback require Nonlinear. |
| `facts.go` | rust/crates/engine/src/facts.rs, rust/crates/engine/src/evidence.rs, rust/crates/engine/src/collect.rs | Measured host, offline evidence, time and rule provenance. No fleet-scale host qualification. |
| `feed.go` | rust/crates/engine/src/history.rs, rust/crates/engine/src/alerts.rs | Retained changes and durable alert delivery to a bridge. No direct external send or exact wording parity. |
| `firstrun.go` | rust/crates/engine/src/server.rs, web/app/owner.tsx, web/app/board.tsx | React dashboard, routes, setup and device management. Earlier form handlers, HTML command block and no-script parity incomplete. |
| `fit.go` | rust/crates/engine/src/relay.rs, rust/crates/engine/src/main.rs, rust/crates/engine/src/pairing.rs | Signed native relay, batching and heartbeat. No mixed-version protocol or Go pressure negotiation. |
| `fleet.go` | rust/crates/engine/src/relay.rs, rust/crates/engine/src/main.rs, rust/crates/engine/src/pairing.rs | Signed native relay, batching and heartbeat. No mixed-version protocol or Go pressure negotiation. |
| `follow.go` | rust/crates/census/src/inventory.rs, rust/crates/census/src/compare.rs, rust/crates/census/src/discovery.rs, rust/crates/census/src/follow.rs, rust/crates/engine/src/agent.rs | Inventory, consent, pane discovery and diagnostics. Native Unix listener gate outstanding. |
| `ghpath.go` | rust/crates/engine/src/github.rs | Broker-provided installation tokens and GraphQL replace external credential lookup. Live synchronization unqualified. |
| `github.go` | rust/crates/engine/src/github.rs | Broker-provided installation tokens and GraphQL replace external credential lookup. Live synchronization unqualified. |
| `gitrun.go` | rust/crates/engine/src/repo.rs, rust/crates/engine/src/summary.rs, rust/crates/engine/src/agent.rs | Read-only Git and opt-in paths. Repository traversal and linked worktrees require more platform fixtures. |
| `handshake.go` | rust/crates/engine/src/pairing.rs, rust/crates/engine/src/relay.rs, rust/crates/engine/src/facts.rs | Two-code enrollment and signed reader. Native profiles only. Old identities need controlled re-enrollment. |
| `holds.go` | rust/crates/census/src/times.rs, rust/crates/census/src/screen.rs, rust/crates/engine/src/history.rs | Classification and durable projection. Go checkpoints are not native Rust checkpoints. |
| `host.go` | rust/crates/engine/src/facts.rs, rust/crates/engine/src/evidence.rs, rust/crates/engine/src/collect.rs | Measured host, offline evidence, time and rule provenance. No fleet-scale host qualification. |
| `install.go` | rust/crates/engine/src/release.rs, rust/crates/engine/src/install.rs | Local verification only. Fetch, switching, post-install probes and rollback require Nonlinear. |
| `livemodel.go` | rust/crates/census/src/agy.rs, rust/crates/census/src/logs.rs, rust/crates/engine/src/collect.rs | Harness log discovery, live model and usage attribution. Real provider log versions require replay. |
| `load.go` | rust/crates/engine/src/process.rs, rust/crates/engine/src/collect.rs, rust/crates/engine/src/control.rs, rust/crates/hd-darwin/src/native.rs | Process evidence and scheduling. Adaptive resource policy and native macOS costs unqualified. |
| `login.go` | rust/crates/engine/src/auth.rs, rust/crates/engine/src/oidc.rs, rust/crates/engine/src/agent.rs | Session, password and OIDC flows. Legacy cookies and recovery sessions must be reissued. |
| `logs.go` | rust/crates/census/src/agy.rs, rust/crates/census/src/logs.rs, rust/crates/engine/src/collect.rs | Harness log discovery, live model and usage attribution. Real provider log versions require replay. |
| `mailcounts.go` | rust/crates/census/src/mail.rs, rust/crates/engine/src/collect.rs | Mail evidence via census. Production service connectivity unverified. |
| `main.go` | rust/crates/engine/src/main.rs, rust/crates/engine/src/server.rs, rust/crates/engine/src/agent.rs | Single entrypoint. Use discovery for the supported grammar. Legacy flag compatibility incomplete. |
| `migrate.go` | rust/crates/engine/src/install.rs, rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs | Stopped telemetry import and path migration. No full legacy service or account conversion. |
| `model.go` | rust/crates/census/src/times.rs, rust/crates/census/src/screen.rs, rust/crates/engine/src/history.rs | Classification and durable projection. Go checkpoints are not native Rust checkpoints. |
| `note.go` | rust/crates/engine/src/history.rs, rust/crates/engine/src/alerts.rs | Retained changes and durable alert delivery to a bridge. No direct external send or exact wording parity. |
| `notices.go` | LICENSE, tests/dostoevsky-LICENSE.txt | Go license page retired. Final dependency notice inventory required before release. |
| `offline.go` | rust/crates/engine/src/facts.rs, rust/crates/engine/src/evidence.rs, rust/crates/engine/src/collect.rs | Measured host, offline evidence, time and rule provenance. No fleet-scale host qualification. |
| `onboarding.go` | rust/crates/census/src/inventory.rs, rust/crates/census/src/compare.rs, rust/crates/census/src/discovery.rs, rust/crates/census/src/follow.rs, rust/crates/engine/src/agent.rs | Inventory, consent, pane discovery and diagnostics. Native Unix listener gate outstanding. |
| `outbox.go` | rust/crates/engine/src/relay.rs, rust/crates/hd-journal/src/lib.rs, rust/crates/engine/src/history.rs | Native outbox and retention. Snapshot compaction, physical disk pressure and dropped ranges need further equivalence tests. |
| `outbox_budget.go` | rust/crates/engine/src/relay.rs, rust/crates/hd-journal/src/lib.rs, rust/crates/engine/src/history.rs | Native outbox and retention. Snapshot compaction, physical disk pressure and dropped ranges need further equivalence tests. |
| `outbox_compact.go` | rust/crates/engine/src/relay.rs, rust/crates/hd-journal/src/lib.rs, rust/crates/engine/src/history.rs | Native outbox and retention. Snapshot compaction, physical disk pressure and dropped ranges need further equivalence tests. |
| `outbox_disk.go` | rust/crates/engine/src/relay.rs, rust/crates/hd-journal/src/lib.rs, rust/crates/engine/src/history.rs | Native outbox and retention. Snapshot compaction, physical disk pressure and dropped ranges need further equivalence tests. |
| `outbox_migration_archive.go` | rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs | Gap. Only server history and alpha.2 storage supported. Drain old queues independently. Never translate unconfirmed wire offsets. |
| `outbox_migration_cutover.go` | rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs | Gap. Only server history and alpha.2 storage supported. Drain old queues independently. Never translate unconfirmed wire offsets. |
| `outbox_migration_pending.go` | rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs | Gap. Only server history and alpha.2 storage supported. Drain old queues independently. Never translate unconfirmed wire offsets. |
| `outbox_migration_replay.go` | rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs | Gap. Only server history and alpha.2 storage supported. Drain old queues independently. Never translate unconfirmed wire offsets. |
| `outbox_snapshot.go` | rust/crates/engine/src/relay.rs, rust/crates/hd-journal/src/lib.rs, rust/crates/engine/src/history.rs | Native outbox and retention. Snapshot compaction, physical disk pressure and dropped ranges need further equivalence tests. |
| `outbox_wire_offset.go` | rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs | Gap. Only server history and alpha.2 storage supported. Drain old queues independently. Never translate unconfirmed wire offsets. |
| `ownersetup.go` | rust/crates/engine/src/auth.rs, rust/crates/engine/src/server.rs, web/app/owner.tsx | Loopback owner setup replaces the Go administrator recovery-key command. Host account provisioning stays external. |
| `pages.go` | rust/crates/engine/src/server.rs, web/app/owner.tsx, web/app/board.tsx | React dashboard, routes, setup and device management. Earlier form handlers, HTML command block and no-script parity incomplete. |
| `pane_batch.go` | rust/crates/engine/src/collect.rs, rust/crates/census/src/capture.rs, rust/crates/engine/src/control.rs | Bounded tmux sampling with control notifications and rescan. Real terminal CPU gate outstanding. |
| `panes.go` | rust/crates/engine/src/collect.rs, rust/crates/census/src/capture.rs, rust/crates/engine/src/control.rs | Bounded tmux sampling with control notifications and rescan. Real terminal CPU gate outstanding. |
| `password.go` | rust/crates/engine/src/auth.rs, rust/crates/engine/src/oidc.rs, rust/crates/engine/src/agent.rs | Session, password and OIDC flows. Legacy cookies and recovery sessions must be reissued. |
| `process.go` | rust/crates/engine/src/process.rs, rust/crates/engine/src/collect.rs, rust/crates/engine/src/control.rs, rust/crates/hd-darwin/src/native.rs | Process evidence and scheduling. Adaptive resource policy and native macOS costs unqualified. |
| `reader.go` | rust/crates/engine/src/pairing.rs, rust/crates/engine/src/relay.rs, rust/crates/engine/src/facts.rs | Two-code enrollment and signed reader. Native profiles only. Old identities need controlled re-enrollment. |
| `repocmd.go` | rust/crates/engine/src/repo.rs, rust/crates/engine/src/summary.rs, rust/crates/engine/src/agent.rs | Read-only Git and opt-in paths. Repository traversal and linked worktrees require more platform fixtures. |
| `repository.go` | rust/crates/engine/src/summary.rs, rust/crates/engine/src/history.rs, rust/crates/engine/src/repo.rs, rust/crates/engine/src/github.rs | Worktrees, repo history, branch divergence and owner data. Exact chart and remote PR reconciliation incomplete. |
| `retention.go` | rust/crates/engine/src/relay.rs, rust/crates/hd-journal/src/lib.rs, rust/crates/engine/src/history.rs | Native outbox and retention. Snapshot compaction, physical disk pressure and dropped ranges need further equivalence tests. |
| `roots.go` | rust/crates/engine/src/repo.rs, rust/crates/engine/src/summary.rs, rust/crates/engine/src/agent.rs | Read-only Git and opt-in paths. Repository traversal and linked worktrees require more platform fixtures. |
| `runas.go` | rust/crates/engine/src/install.rs, rust/crates/engine/src/main.rs, deployment/requirements.json | External service lifecycle. Nonlinear must create labels and accounts and verify permissions. |
| `scan.go` | rust/crates/engine/src/repo.rs, rust/crates/engine/src/summary.rs, rust/crates/engine/src/agent.rs | Read-only Git and opt-in paths. Repository traversal and linked worktrees require more platform fixtures. |
| `settings.go` | rust/crates/engine/src/server.rs, web/app/owner.tsx, web/app/board.tsx | React dashboard, routes, setup and device management. Earlier form handlers, HTML command block and no-script parity incomplete. |
| `setup.go` | rust/crates/engine/src/install.rs, rust/crates/engine/src/main.rs, deployment/requirements.json | External service lifecycle. Nonlinear must create labels and accounts and verify permissions. |
| `shell.go` | rust/crates/engine/src/server.rs, web/app/owner.tsx, web/app/board.tsx | React dashboard, routes, setup and device management. Earlier form handlers, HTML command block and no-script parity incomplete. |
| `summary.go` | rust/crates/engine/src/summary.rs, rust/crates/engine/src/history.rs, rust/crates/engine/src/repo.rs, rust/crates/engine/src/github.rs | Worktrees, repo history, branch divergence and owner data. Exact chart and remote PR reconciliation incomplete. |
| `tty_darwin.go` | rust/crates/engine/src/agent.rs, rust/crates/engine/src/pairing.rs | Use stdin and browser approval. No local terminal echo control. Use private pipes for secrets. |
| `tty_linux.go` | rust/crates/engine/src/agent.rs, rust/crates/engine/src/pairing.rs | Use stdin and browser approval. No local terminal echo control. Use private pipes for secrets. |
| `updater.go` | rust/crates/engine/src/release.rs, rust/crates/engine/src/install.rs | Local verification only. Fetch, switching, post-install probes and rollback require Nonlinear. |
| `upgrade.go` | rust/crates/engine/src/release.rs, rust/crates/engine/src/install.rs | Local verification only. Fetch, switching, post-install probes and rollback require Nonlinear. |
| `usage.go` | rust/crates/engine/src/process.rs, rust/crates/engine/src/collect.rs, rust/crates/engine/src/control.rs, rust/crates/hd-darwin/src/native.rs | Process evidence and scheduling. Adaptive resource policy and native macOS costs unqualified. |
| `version.go` | rust/crates/engine/src/release.rs, rust/crates/engine/src/install.rs | Local verification only. Fetch, switching, post-install probes and rollback require Nonlinear. |
| `wire.go` | rust/crates/engine/src/relay.rs, rust/crates/engine/src/main.rs, rust/crates/engine/src/pairing.rs | Signed native relay, batching and heartbeat. No mixed-version protocol or Go pressure negotiation. |

## Generator · 1

| Original source | Review targets | Scope and remaining gaps |
| --- | --- | --- |
| `rust/tools/unicode.go` | rust/crates/census/src/unicode.rs | Generated Rust table retained. Unicode refresh generator still needed. |

## Dependency · 14

Replaced by Rust Dostoevsky. No claim of porting unused upstream APIs.

| Original source | Review targets |
| --- | --- |
| `vendor/github.com/rodriveracom/dostoevsky/backup.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/batch.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/journal.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/node.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/notify.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/peers.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/publish_batch.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/publish_queue.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/retention.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/sketch/hll.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/sketch/latency.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/stream.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/sync_linux.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |
| `vendor/github.com/rodriveracom/dostoevsky/sync_other.go` | vendor/dostoevsky, rust/crates/hd-journal/src/lib.rs |

## Original tests · 98

Original test inventory only. Compare Rust tests, docs/contracts.tsv and integration logs. No case-for-case equivalence claim.

| Original source | Review targets |
| --- | --- |
| `activity_test.go` | rust/crates/census/src/activity.rs, rust/crates/engine/src/activity.rs, web/app/owner.tsx, web/app/board.tsx |
| `addrows_test.go` | rust/crates, tests |
| `agy_test.go` | rust/crates/census/src/agy.rs, rust/crates/census/src/logs.rs, rust/crates/engine/src/collect.rs |
| `boardlive_test.go` | rust/crates, tests |
| `bounded_test.go` | rust/crates/engine/src/collect.rs, rust/crates/census/src/capture.rs, rust/crates/engine/src/control.rs |
| `branch_review_test.go` | rust/crates, tests |
| `byrepo_test.go` | rust/crates, tests |
| `census_cli_contract_test.go` | rust/crates, tests |
| `census_contract_test.go` | rust/crates, tests |
| `census_facts_contract_test.go` | rust/crates, tests |
| `census_test.go` | rust/crates/census/src/inventory.rs, rust/crates/census/src/compare.rs, rust/crates/census/src/discovery.rs, rust/crates/census/src/follow.rs, rust/crates/engine/src/agent.rs |
| `checkpoint_review_test.go` | rust/crates, tests |
| `collector_initial_test.go` | rust/crates, tests |
| `collector_version_test.go` | rust/crates, tests |
| `collectorstart_test.go` | rust/crates/engine/src/relay.rs, rust/crates/engine/src/main.rs, rust/crates/engine/src/pairing.rs |
| `compare_contract_test.go` | rust/crates, tests |
| `compare_run_contract_test.go` | rust/crates, tests |
| `compare_test.go` | rust/crates/census/src/inventory.rs, rust/crates/census/src/compare.rs, rust/crates/census/src/discovery.rs, rust/crates/census/src/follow.rs, rust/crates/engine/src/agent.rs |
| `conflicts_review_test.go` | rust/crates, tests |
| `contracts_test.go` | rust/crates, tests |
| `count_test.go` | rust/crates/engine/src/relay.rs, rust/crates/engine/src/server.rs |
| `delivery_test.go` | rust/crates, tests |
| `devicelist_choose_test.go` | rust/crates, tests |
| `discover_test.go` | rust/crates/census/src/inventory.rs, rust/crates/census/src/compare.rs, rust/crates/census/src/discovery.rs, rust/crates/census/src/follow.rs, rust/crates/engine/src/agent.rs |
| `discovery_run_contract_test.go` | rust/crates, tests |
| `editinventory_test.go` | rust/crates, tests |
| `facts_test.go` | rust/crates/engine/src/facts.rs, rust/crates/engine/src/evidence.rs, rust/crates/engine/src/collect.rs |
| `firstrun_test.go` | rust/crates/engine/src/server.rs, web/app/owner.tsx, web/app/board.tsx |
| `flags_test.go` | rust/crates, tests |
| `follow_test.go` | rust/crates/census/src/inventory.rs, rust/crates/census/src/compare.rs, rust/crates/census/src/discovery.rs, rust/crates/census/src/follow.rs, rust/crates/engine/src/agent.rs |
| `freshness_test.go` | rust/crates, tests |
| `ghpath_test.go` | rust/crates/engine/src/github.rs |
| `github_app_contract_test.go` | rust/crates, tests |
| `github_test.go` | rust/crates/engine/src/github.rs |
| `handshake_test.go` | rust/crates/engine/src/pairing.rs, rust/crates/engine/src/relay.rs, rust/crates/engine/src/facts.rs |
| `host_test.go` | rust/crates/engine/src/facts.rs, rust/crates/engine/src/evidence.rs, rust/crates/engine/src/collect.rs |
| `inventory_contract_test.go` | rust/crates, tests |
| `jobs_test.go` | rust/crates, tests |
| `livemodel_test.go` | rust/crates/census/src/agy.rs, rust/crates/census/src/logs.rs, rust/crates/engine/src/collect.rs |
| `load_test.go` | rust/crates/engine/src/process.rs, rust/crates/engine/src/collect.rs, rust/crates/engine/src/control.rs, rust/crates/hd-darwin/src/native.rs |
| `locale_test.go` | rust/crates, tests |
| `logs_test.go` | rust/crates/census/src/agy.rs, rust/crates/census/src/logs.rs, rust/crates/engine/src/collect.rs |
| `mailcounter_contract_test.go` | rust/crates, tests |
| `mailcounts_test.go` | rust/crates/census/src/mail.rs, rust/crates/engine/src/collect.rs |
| `main_test.go` | rust/crates/engine/src/main.rs, rust/crates/engine/src/server.rs, rust/crates/engine/src/agent.rs |
| `managed_guard_test.go` | rust/crates, tests |
| `migrate_test.go` | rust/crates/engine/src/install.rs, rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs |
| `model_test.go` | rust/crates/census/src/times.rs, rust/crates/census/src/screen.rs, rust/crates/engine/src/history.rs |
| `note_test.go` | rust/crates/engine/src/history.rs, rust/crates/engine/src/alerts.rs |
| `observed_contract_test.go` | rust/crates, tests |
| `offline_test.go` | rust/crates/engine/src/facts.rs, rust/crates/engine/src/evidence.rs, rust/crates/engine/src/collect.rs |
| `onboarding_test.go` | rust/crates/census/src/inventory.rs, rust/crates/census/src/compare.rs, rust/crates/census/src/discovery.rs, rust/crates/census/src/follow.rs, rust/crates/engine/src/agent.rs |
| `outbox_budget_test.go` | rust/crates/engine/src/relay.rs, rust/crates/hd-journal/src/lib.rs, rust/crates/engine/src/history.rs |
| `outbox_compact_test.go` | rust/crates/engine/src/relay.rs, rust/crates/hd-journal/src/lib.rs, rust/crates/engine/src/history.rs |
| `outbox_migration_archive_test.go` | rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs |
| `outbox_migration_cutover_test.go` | rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs |
| `outbox_migration_pending_test.go` | rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs |
| `outbox_migration_refusal_test.go` | rust/crates, tests |
| `outbox_migration_replay_test.go` | rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs |
| `outbox_retention_test.go` | rust/crates, tests |
| `outbox_snapshot_test.go` | rust/crates/engine/src/relay.rs, rust/crates/hd-journal/src/lib.rs, rust/crates/engine/src/history.rs |
| `outbox_wire_offset_test.go` | rust/crates/engine/src/legacy.rs, rust/crates/engine/src/agent.rs |
| `ownersetup_test.go` | rust/crates/engine/src/auth.rs, rust/crates/engine/src/server.rs, web/app/owner.tsx |
| `pages_test.go` | rust/crates/engine/src/server.rs, web/app/owner.tsx, web/app/board.tsx |
| `pairing_review_test.go` | rust/crates, tests |
| `pane_review_test.go` | rust/crates, tests |
| `password_test.go` | rust/crates/engine/src/auth.rs, rust/crates/engine/src/oidc.rs, rust/crates/engine/src/agent.rs |
| `permalinks_test.go` | rust/crates, tests |
| `plural_test.go` | rust/crates, tests |
| `prage_test.go` | rust/crates, tests |
| `project_test.go` | rust/crates, tests |
| `quietrow_test.go` | rust/crates, tests |
| `reader_test.go` | rust/crates/engine/src/pairing.rs, rust/crates/engine/src/relay.rs, rust/crates/engine/src/facts.rs |
| `release_test.go` | rust/crates, tests |
| `repository_test.go` | rust/crates/engine/src/summary.rs, rust/crates/engine/src/history.rs, rust/crates/engine/src/repo.rs, rust/crates/engine/src/github.rs |
| `retention_plan_test.go` | rust/crates, tests |
| `retention_review_test.go` | rust/crates, tests |
| `review28_test.go` | rust/crates, tests |
| `rewrite_test.go` | rust/crates, tests |
| `routes_test.go` | rust/crates, tests |
| `runners_test.go` | rust/crates, tests |
| `scan_test.go` | rust/crates/engine/src/repo.rs, rust/crates/engine/src/summary.rs, rust/crates/engine/src/agent.rs |
| `screens_test.go` | rust/crates, tests |
| `settings_test.go` | rust/crates/engine/src/server.rs, web/app/owner.tsx, web/app/board.tsx |
| `setup_test.go` | rust/crates/engine/src/install.rs, rust/crates/engine/src/main.rs, deployment/requirements.json |
| `signout_record_test.go` | rust/crates, tests |
| `sort_test.go` | rust/crates, tests |
| `split_test.go` | rust/crates, tests |
| `standalone_settings_test.go` | rust/crates, tests |
| `status_review_test.go` | rust/crates, tests |
| `store_recovery_test.go` | rust/crates, tests |
| `summary_test.go` | rust/crates/engine/src/summary.rs, rust/crates/engine/src/history.rs, rust/crates/engine/src/repo.rs, rust/crates/engine/src/github.rs |
| `sweep_contract_test.go` | rust/crates, tests |
| `sweep_run_contract_test.go` | rust/crates, tests |
| `transport_review_test.go` | rust/crates, tests |
| `updater_test.go` | rust/crates/engine/src/release.rs, rust/crates/engine/src/install.rs |
| `urgent_live_regression_test.go` | rust/crates, tests |
| `visibility_review_test.go` | rust/crates, tests |
