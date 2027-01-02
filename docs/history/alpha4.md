# Harnessdoctor 0.7.0-alpha.4 · Council response and release decision

30 December 2026 · Source-only candidate 6c91 · **Production activation blocked**

Keep Go 0.6.7 authoritative on existing hosts. No binary, signed release, service installation, host change or production credential is included. The source tree contains zero Go files and one user-facing Cargo binary. That establishes the language and CLI boundary. Functional and operational parity remain incomplete.

## Evidence

| Check | Observed result | Limit |
|---|---|---|
| Linux x86-64 Rust release tests, serialized | 220 passed, 1 failed, 4 ignored | census_command failed at UnixListener::bind with EPERM in tests/census.rs line 127. A managed gate must repeat this with Unix sockets enabled. |
| Concurrent run | 219 passed, 2 failed, 4 ignored | Same socket denial plus a 6.75 ms hundred-screen timing failure. The timing case passed on the serialized run. Keep this as performance risk. |
| Native receiver interruption | Three signed changes recovered in order after SIGKILL between receipt and projection. Reused nonce rejected. A second restart kept the same result. | One injected failure boundary. Does not cover power loss, every checkpoint boundary or all repository payloads. |
| 74 simulated panes, 300 s receiver outage | All 2,220 ordered transitions recovered. Collector and reaped children averaged 4.347% of one core. | Intermediate alpha.4 build before final identity and packaging changes. Missed the 0.70% ceiling by a factor of 6.21. |
| Final 40 s repeat | 296 of 296 recovered, 5.15% CPU | Short run with concurrent work. No equivalent Go baseline on this machine. |
| Live rendering | 83 ms for one live table update, 219 ms for a separate SSE transition. A 1,040-pane simulated sweep took 116 ms. | Samples only. No p95, end-to-end WAN guarantee or real tmux qualification. |
| UI | Next export, type checking, 11 tests, token lint, browser navigation, dark mode, keyboard palette, phone width and a no-script session check passed. | First smoke run logged a closed stream on teardown. Repeating with browser closed first passed, including updates and security. No exhaustive screenshot parity claim. |
| Boundaries | Canonical path matrix, agent errors, migration twice, tampered bundle rejection, missing trust, blocked activation, TLS, owner session persistence, withdrawal, signed relay and OIDC start/state rejection checked. | No production trust root, OpenPassword token exchange, Nonlinear profile, Apple signer or macOS machine involved. |

Evidence is under tests/*-results.txt. The workspace used an unprivileged isolated account and disk staging under the workspace's simulated runner layout. This is not the designated ac-zeo-runner account, a host lease or a managed gate receipt. The managed gate refuses the wrong account or checkout root. The retained 58 contract JSON files are specifications. A passing Rust test total does not prove all 58 suites.

## Policy implementation

| Requirement | Delivered | Outstanding |
|---|---|---|
| One Rust product | harnessdoctor server, collector, status, upgrade and migrate-paths plus discovery, local diagnostics, repository consent, streaming and storage operations. Aliases stay inside one executable. React/TypeScript remains the UI. | Git and tmux are external tools. Native libraries and platform utilities remain. No claim of a transitive Rust-only dependency graph. |
| Filesystem | install.rs resolves user/system paths, stable service labels, releases, current, backups, logs, trust and one shared executable location. Private creation for config and staging. | Layout resolution is not enforcement of ACLs. Explicit fixture paths are possible. Nonlinear must provision actual accounts, ownership, modes, read-only releases and narrowly scoped writable mounts. |
| Role separation | OpenPassword OIDC client, signed artifact verification, Nonlinear requirements and refusal of system service activation. No OS package manager, SSH or Caddy automation. | Host drift and rollback need a real managed profile. Pomar isolation and signer custody need external evidence. This block applies to the supplied application paths and is not a sandbox against someone rebuilding the source. |
| Migration | Canonical-first read, deprecation warning, stopped user-role copy with digests, backup, inventory validation and journal inspection. See MIGRATION.md. | No live unit rewrite, automatic system migration or live post-switch probe. A receipt cannot make three roots atomic. Nonlinear must stop writers and supervise a reversible switch. |
| Delivery | CLI and owner UI verify an Ed25519 manifest and digests. Activation and rollback disabled. No package in this handoff. | Missing trusted GitHub publication, Apple signing and notarization, safe extraction, downgrade controls, health-gated atomic switch and automatic rollback. These require the approved deployment plane. |
| Review gate | Cargo metadata checks one binary. Source scanner checks Go, backup debris, known forbidden targets and role names. Managed build wrapper checks account, host lease, toolchain location and runner paths. | Pattern matching cannot guarantee path safety. Require protected CI, ephemeral disposable workers with no credentials and independent review for fork changes. Workflow skips external fork execution on self-hosted machines. Runner administration and pinned versions remain host duties. |
| UI | All 26 original web/app files preserved, 23 hash-identical. board.tsx, document.tsx and layout.tsx adapted. owner.tsx and owner.css added. ROUTES.md, docs/UI-comparison.tsv and docs/previews included. | Full legacy account, trusted-device, activity, update and no-script flows still need parity. A rendered route is insufficient acceptance evidence. |

The filesystem table and service-account paragraph differ on Linux state. I used /var/lib/ac.zeo/ac.zeo.harnessdoctor with service subdirectories and /var/log/ac.zeo/harnessdoctor. The account gets access only to those assigned roots. Role labels use ac.zeo.harnessdoctor.server and ac.zeo.harnessdoctor.collector. OS accounts follow the explicit account rules ac-zeo-harnessdoctor and _zs-harnessdoctor. For unspecified Linux user data I used ~/.local/share/ac.zeo.harnessdoctor and ~/.local/state/ac.zeo/harnessdoctor/logs. User config uses ~/.config/ac.zeo/harnessdoctor. The web UI is embedded, so no second site installation is needed.

## Review decisions and remaining migration work

### 1. Dostoevsky and crash recovery · partial

I agree that a signed receipt must survive a receiver restart even when projection has not run. The supplied Dostoevsky core stores observations, repository change summaries, the sender outbox and received records. The sender commits native group wire after verifying the receipt. The receiver replays group board into history, records a source key and position, then advances the checkpoint. Source metadata is removed from public session rows. The old acknowledgement file is a migration input. A 512-row hot window falls back to native indexed reads in pages of up to 128. The retention search uses indexed byte positions and binary search. A 700-row fixture exercises replay outside the hot window.

I disagree that putting every writer into one node guarantees atomicity. A collector must continue durably during receiver outages. A local group commit also needs a demonstrated atomic append-and-offset contract before it can replace recovery logic. Keep durable storage per independent writer. For collocated receiver topics, benchmark a single writer with a recoverable projection and fault injection at every append and checkpoint. The separate local logs still incur extra synchronization work.

Remaining work includes bounded receiver retention, sender backlog memory, refusal records, persisted repository versions and complete restart reconstruction without scanning old history. No SegmentedNode conversion or constant-time guarantee. A binary search is logarithmic. Retained read failures can still surface as a cursor reset. Qualify corruption handling, disk-full behavior, 1 GiB and 30-day retention and interrupted upgrades before claiming zero loss. Changing the node name cannot establish Go compatibility across topic schemas, offsets, groups, sketches and checkpoints. Require fixture-by-fixture replay equivalence on copies before reusing any Go store.

### 2. Collector CPU and evidence · missed target

I agree with collapsing Linux process discovery into one procfs walk and merging macOS process sampling. Socket evidence now requires a working session with flat transcript and unchanged screen for at least 30 seconds. The Linux check still reads TCP tables for suspects. macOS uses bounded lsof and needs native validation. Unknown evidence must stay unknown.

The periodic collector still pays for pane capture and serialization. The fixture demonstrates an overall CPU problem but cannot isolate the contribution of each subprocess. I would instrument per-stage CPU and bytes first, then test a read-only tmux control stream with 150–250 ms coalescing, a 15-second reconciliation sweep, reconnect handling and an assertion that attaching does not affect operator sessions. That stream, Linux socket diagnostics filtering and complete serialize-once delivery are outstanding. Also open are quota and transcript edge cases, activity grants and withdrawal across older peers, write attribution, claim verification and platform-specific false-positive calibration.

### 3. Split deployment and identity · partial

I agree with strict host validation, HTTPS transport, per-IP and global password throttles and durable session revocation. Stored session fingerprints survive restart. Changing the configured identity clears previous sessions. The OpenPassword flow checks pinned endpoints, state, PKCE, nonce, RS256 and the configured identity. Local password login is disabled while OIDC is configured. Remote service startup requires TLS, a configured owner, an explicit authority and OpenPassword. Device requests use signed messages with persisted replay protection.

I disagree with treating a network overlay or device signature as owner approval. Retain independent owner authentication and explicit device authorization. The Go double handshake, collector and reader pairing commands, full reader permissions, legacy offset translation, trusted browser management, individual browser revocation and passkey verification are incomplete. Manual device provisioning remains for isolated tests. A shared OpenPassword passkey policy would avoid a separate credential store, subject to proof of equivalent recovery and revocation. No two-host Tailscale, live OIDC or native Apple browser test was performed.

### 4. Repository services, alerts and releases · partial

Local Git inventory, worktree detail, consent checks and repository change telemetry are available. Repository versions still rebuild. Cross-host clone identity, in-process Git, ownership and conflict analytics and automatic classification remain incomplete. The GitHub helper contracts do not supply a live service. /api/github returns an empty array. GitHub App authorization, GraphQL synchronization, PR ages and rate-limit recovery need an approved installation and fixture-backed integration. Prefer OpenPassword-brokered short-lived installation credentials over copying an App signing key into this monitor.

Inbox counts inform classification. There is no durable seat-alerts delivery worker. A retry worker needs a stable event ID, destination deduplication, an acknowledgement contract and a native consumer checkpoint advanced only after acceptance. Require a crash-after-send test and recipient consent before enabling external delivery. No alerts were sent.

I agree with signed release review in both interfaces. I disagree with giving a telemetry daemon write access to immutable releases. The approved design is an authenticated request to Nonlinear, with a human approval when required and a verified rollback receipt. The operator explicitly selected source-only delivery, so no activation action was connected. Keep the production gate closed until the missing integrations, managed tests and live rollback rehearsal pass.
