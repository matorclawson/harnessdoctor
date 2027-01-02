# Harnessdoctor 0.7.0-alpha.6 · Go replacement review

30 December 2026 · Source candidate b642 · **Production activation blocked**

One Cargo executable target, harnessdoctor. The engine, server, collector and device clients are Rust. The original React and TypeScript application remains the UI. Native Rust Dostoevsky stores observations, repository changes, outbox entries and receiver records. The demo remains in memory. The archive contains no Go source, Go build tools, production binaries, keys or release signatures. Git and tmux are still external tools. This is not a claim of dependency-free execution.

## What changed

| Area | Implementation and evidence |
|---|---|
| Observation quality | Rust now selects the measured machine name with last-known and inventory fallback, reports flag source and time, handles offline records and compares pane and board classifications. The collector reuses parsed inventory until configuration changes. |
| Repository telemetry | A bounded commit graph computes branch counts while avoiding repeated walks through shared histories. Worktree identity and device ownership feed repository views. Private path sharing needs separate consent. Withdrawal is tested across replay. |
| Pull requests | The server polls configured GitHub owners over GraphQL, handles pagination, request limits, rate resets, CI status, stale data and old versus quiet PRs. The CLI exposes github. The owner endpoint now serves data. The restricted reader receives counts without PR titles. Tests use fixtures. No live organization was queried. |
| Pairing | Collector and reader enrollment share the existing binary and owner Devices screen. Short-lived codes, key confirmation, proof of possession, session revalidation, role checks and durable revocation replace manual-only provisioning. A disk write failure returns 503 without changing approved state. |
| Activity | The owner and collector must each opt in. A worker verifies a signed grant before extracting an excerpt from an explicitly configured log. The original board displays it separately from stored history. Tests cover consent, owner visibility, withdrawal, reader exclusion and watch history exclusion. Filters cannot guarantee every secret is recognized. |
| Data migration | storage import-go validates retained server observations, preserves consecutive same-state samples, imports the latest board's rolling changes and compares the reopened native data with the sanitized input before publishing. The old import-journal command remains a limited transition extractor. |
| Concurrency | The health page, device roster and activity requests no longer take the peer lock while holding the board lock. This removes a lock-order inversion with concurrent receipt projection. |

## What I agree with

Complete the Rust replacement at the behavior boundary. A source scan alone cannot show that old devices reconnect, that lost acknowledgments recover or that the same evidence produces the same board. The index in docs/go-migration.tsv records paths, source digests, function names, review targets and limits for 77 product files, 98 test files, 14 vendored files and one generator. It is an inventory of all 190 originals. A row pointing to a module is not an equivalence certificate.

Preserve the original UI. Of 26 original files under web/app, 23 remain byte-identical. See docs/UI-comparison.tsv for hashes and docs/previews for rendered views. Browser tests exercise the live board, session detail, attention, repository and worktree screens, theme, responsive layout, owner setup, sign-in, pairing and security. No pixel equivalence claim.

## Decisions and remaining differences

| Unfinished or deliberately changed | Reason and stronger approach |
|---|---|
| Go collector outbox archive, pending facts, cutover markers, compaction, wire base and dropped ranges | Inferring a new offset can silently duplicate or skip telemetry. Keep old writers authoritative. Freeze a copy, reconcile each receiver's accepted floor and pending records, and prove repeatable drain under interrupted delivery before switching. The server importer does not convert a pending collector queue. |
| Legacy fleet, claims, recovery credentials and pairing wire compatibility | New device profiles and consent grants require a new handshake. Existing Go devices cannot use it unchanged. Rehearse side-by-side enrollment and compare signed receipts before retiring each identity. The segmented evaluation reserves 32 dynamic identities and does not recycle revoked slots. A lost final enrollment response can require operator reconciliation. |
| Historical data beyond retained observations | Device ownership, Git registers, older board snapshots, checkpoints, alert delivery positions and consumer cursors are not imported. Preserve the full original archive. Validate the retained range and last states, rebuild live inventory and reconcile outstanding alerts independently. |
| Automatic activity on discovered logs | Automatically exporting newly discovered text widens disclosure without an explicit path decision. Keep sharing disabled on boot and require two-sided consent. Automatic discovery should require separate scoped permission and expiry. |
| Git and provider parity | The Rust owner worker uses broker-supplied installation tokens. It does not mint tokens from an app signing key or shell out to a credential CLI. Live provider permissions, per-branch association coverage, large graph limits, remote links and stale cache behavior require qualification on representative repositories. GitHub polling is separate from live local telemetry. |
| Legacy presentation and helper commands | Earlier command flags, hand-authored HTML forms, no-script behavior, exact message text, terminal echo management, license pages and provider-specific account discovery are not fully reproduced. Keep one discoverable CLI. Use private pipes, browser approval and explicit migration adapters where a real client needs them. Regenerate dependency notices and the Unicode table tool before release. |
| Platform telemetry, durability and adaptive load | Real tmux, Linux Unix sockets and SOCK_DIAG, native macOS process and socket behavior, full disk pressure, sustained large-store restart and long-term retention need a managed runner. Fixture timings cannot establish production capacity. |
| Identity and notifications | OIDC and alert retries have local tests. Live OpenPassword registration, passkey recovery, immediate upstream revocation and OpenAgentInbox deduplication remain external. Local passkey code is inactive. Avoid a second production identity authority. |
| Host lifecycle and release | Local verification and migration do not authorize host mutation. Nonlinear must own account creation, unit migration, drift checks, signed release delivery, protected staging, atomic switch and rollback. No production trust root, Apple signing, notarization or live rollback was exercised. One-click activation stays blocked. |
| Original Go tests and dependencies | Rust uses its own native Dostoevsky implementation. Unused vendor APIs were not separately ported. All 58 v1 fixture files have Rust references, including the 13 previously missing. The 98 Go test files have not been proven equivalent case by case. Keep differential runs and real kernel tests as release gates. |

## Evidence

All runs used isolated, non-root disk staging. This environment cannot stand in for a leased gate host. The managed release gate remains red.

- Serial and parallel Rust runs each reported 244 passed, one failed and five ignored. The non-socket census cases now run separately. The live Unix listener test failed with EPERM. The separately forced kernel diagnostics test failed because SOCK_DIAG was unavailable.
- The 100-screen averages were 1.966 ms serial and 1.891 ms parallel. A separate simulated 1,040-pane sweep took 100 ms. Type checking, static UI export, all 11 frontend tests and ZEO token lint passed.
- The browser updated a live row in 292 ms without reloading. A separate SSE sample took 237 ms. Neither is a percentile or a sub-250 ms guarantee.
- The original four-record Go fixture and a generated 620-record sequence beginning at offset 100 imported into Dostoevsky. The test reopened the server, paged through every row, checked excluded fields, refused a torn frame and refused overwrite. Restart tests also cover signed relay, replay, nonce persistence, lost alert replies and revocation.
- The final 40-second segmented outage recovered all 296 transitions with seven pane listings. CPU was 0.95% of one core. An earlier 40-second run after caching parsed inventories measured 0.675%. The variation matters because the target is below 0.70%. Both values are samples.
- The five-minute test started after the inventory cache change and before the final optional activity worker and lock ordering edits. It used 74 simulated panes, a real elapsed outage, signed HTTP, separate processes and a segmented receiver. CPU includes collector threads and reaped children. The external tmux server, long-lived simulated viewer and receiver are excluded. It cannot certify the final build or a real terminal host.
- The 300-second run recovered 2,220 of 2,220 ordered transitions with 34 listings. At 0.837% CPU it failed the enforced threshold. Preserve that test as a blocker. Profile process snapshots, serialization, journal writes and retry wakeups on a leased host before changing the sampling policy.

## Reproduction and handoff

Start with OPERATOR.md, MIGRATION.md, ROUTES.md, docs/commands.json and docs/go-migration.tsv. Tests in tests/integration-results.txt cover the final source. tests/outage-results.txt records the earlier five-minute failure. Serial and parallel logs include the unresolved kernel checks. Earlier reviews in docs/history are historical. SHA256SUMS checks source integrity only. The archive is not a signed release.
