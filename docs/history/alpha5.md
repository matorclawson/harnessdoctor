# Harnessdoctor 0.7.0-alpha.5 · Council review 8e42

30 December 2026 · **Source only. Production activation blocked. Keep Go 0.6.7 authoritative.**

## Decision

I took the collector first, then receiver durability and cursor handling, then migration and qualification. The source retains a single Rust executable target and the supplied React/TypeScript interface. No binaries, install commands that activate releases, signing material or deployed services accompany the candidate.

## Results

| Check | Outcome |
|---|---|
| 74 simulated panes, receiver offline for 300 seconds | 2,220 of 2,220 ordered changes recovered. 33 pane listings including startup. 1.09% of one core vs 4.347% in alpha.4, a 74.9% reduction. The <0.70% gate failed. |
| 40 seconds, final source with segmented receiver | 296 of 296 ordered changes recovered. 7 listings, 1.35% CPU. |
| Polling fallback, 30 seconds | 222 of 222 changes recovered. 31 listings, 2.933% CPU. This short run is a fallback check, not a controlled A/B trial. |
| 100-screen timing, 5 ms budget | 1.699 ms serialized and 1.720 ms concurrent, both better than the 2.5 ms margin threshold. The prior concurrent run failed at 6.75 ms. |
| Rust workspace serial and concurrent | Each reported 227 passed, 1 failed and 5 ignored. census_command failed when the sandbox denied UnixListener::bind. |
| Linux socket diagnostics | Synthetic valid, truncated, interrupted and mismatched sequence frames tested. Separate live test failed because the sandbox denies creating a NETLINK_SOCK_DIAG socket with EPERM. No live kernel qualification. |
| Browser | 84 ms live update, separate SSE sample 235 ms. Earlier live sample reached 290 ms. No latency percentile or sub-250 ms guarantee. Browser smoke, responsive layout, palette, theme, TypeScript checks and all 11 frontend tests passed. |
| Scale | A synthetic 1,040-pane sweep took 95 ms elapsed. Wall time does not measure CPU consumption. |
| Storage | SIGKILL after signed receipt and before projection tested in both formats. Three changes replayed in order, nonce replay rejected, no duplicate approval on second restart. A 4,096-row snapshot plus a tail update recovered correctly. Damaged checkpoint rejected. |
| Recovery | Migration resumed across four publication boundaries and refused altered data. Alert retry preserved identical HTTP header and body across a process kill. HTTP, SSE and health counters tested. |
| Contract qualification | 58 fixture files inventoried, 45 have a literal Rust source reference, 13 unmapped. A reference does not prove every case ran. The managed gate remains red. |

The outage fixture uses a simulated tmux control stream with injected notifications, a real elapsed outage, signed HTTP, separate processes and real Dostoevsky storage. CPU includes the collector and reaped children. It excludes the still-running synthetic viewer, external tmux server and receiver. The initial alpha.5 pass took 2.217% of a core and recovered all 2,220 changes. The second long run followed retry and inventory caching changes and preceded the final alert and retention edits. The shorter segmented run tested the final build. Neither long result qualifies a real terminal host.

## A · Collocated storage

**Agree on one physical writer for collocated receiver topics.** Set segmented to true on a fresh evaluation store. This selects the supplied Node::open_segmented API. Seat history, repository changes, per-device receipts and seat-alerts share one native node. The remote sender retains its independent durable outbox. A forwarding collector no longer duplicates all observations into a second default history. Supplying --history explicitly requests the extra audit copy.

**Disagree that publish_batch implies a transactional WriteBatch.** The supplied segmented_node.rs builds multiple record frames with append_record3 and then calls segment_append once. A consumer commit uses a separate operation. There is no demonstrated all-or-nothing receipt, projection and offset transaction. The accepted receipt is the recovery authority. Source positions prevent already applied transitions from being projected twice. Retain this check until the database exposes and tests an atomic batch envelope. Cross-request group commit and sync counts per transition remain unqualified. Nonce and revocation files remain outside the node.

## B · Collector and socket cost

**Agree on event-driven sampling.** A relaying collector with controlSession uses a persistent read-only tmux -C attachment with ignore-size. It coalesces pane IDs for 75 ms, discards terminal content, recaptures affected panes for stable explicit inventories and reconciles every 30 seconds. Disconnects restore polling. It reuses validated configuration bytes and serialized retry bodies until sequence or consent changes. Retries back off to five seconds. Linux asks for CLOSE_WAIT over SOCK_DIAG and intersects socket inodes with suspect processes. Missing kernel access leaves the evidence unknown. The 100-screen loop now uses the shared RustCrypto SHA-256 implementation.

**Disagree with the polling cost model and raw terminal ring.** The previous collector already grouped captures. A control stream contains terminal changes, including escape sequences, rather than a final screen. A dirty notification followed by a bounded capture preserves the existing classifier. CPU still includes process discovery, full-board assembly, evidence and storage. Kernel state filtering still traverses eligible sockets. No claim of complexity proportional solely to dirty panes. Real tmux attachment, several sessions, slow transcript-only changes, reconnect storms and native macOS libproc remain open. The macOS path still uses bounded lsof.

## C · Recovery, retention and cursor semantics

**Agree on typed failures.** Watch returns 409 cursor_ahead, 410 cursor_expired or 503 retained_read_failed with requested, oldestAvailable, current, snapshot and retryable. SSE emits discontinuity. The UI retries an unreadable cursor and visibly requests a reload for gaps. CLI exit 5 distinguishes the two range errors and exit 6 covers retryable storage failure. Health reports discontinuities and restoredCursor.

Segmented board and peer snapshots are digest-checked and tied to an anchor record. The threshold is 4,096 records at a projection boundary, with earlier checkpointing under journal pressure. Repository version, digest and changes persist together. A native 1 GiB journal cap and snapshot-aware retention protect replay floors. The age policy targets 30 days. The cap excludes snapshots, indexes, locks, other service stores and the database's commit reserve.

**Disagree with claiming constant-time reads or a strict 4,096-row recovery maximum.** The engine uses a sparse segment index. Recovery can cross a threshold within a batch, and native open performs its own work. Segment reclamation needs a contiguous obsolete prefix. A slow partition may pin data. Repository inventory is rescanned, and the alert worker replays retained alert IDs. Test full-cap pressure, mixed partition lag, corrupt frames, sustained restart costs and production Go snapshot equivalence before any format cutover. Dense mmap indexing remains an engine-level proposal.

## D · Multi-root migration

**Agree.** The user migration records a durable forward intent with role, staging identifier, state, log and inventory digests. Recovery revalidates each staged or published destination, resumes renames and commits configuration last. Canonical reads stop while an intent is pending. The original data stays intact. See MIGRATION.md.

**Disagree with a service-owned generation swap.** A cross-filesystem exchange cannot give a single atomic commit across independent mounts. Nonlinear must manage release links, accounts, service labels, live probes and rollback. The application provides explicit forward recovery on rerun. It does not switch production links, silently resume on boot or implement backward replay.

## E · Identity, alerts and Git

**Agree on central identity.** OpenPassword sessions now expire at the earlier of provider token expiration or five minutes after validation. This limits exposure but does not implement back-channel revocation or introspection. Provider metadata, live passkey recovery and revocation evidence remain prerequisites to removing the inactive local passkey crate.

**Agree on durable alert delivery.** The optional segmented seat-alerts worker appends before delivery and advances the inbox group only after a 2xx response. It posts minimal metadata to an explicitly configured loopback bridge and retries with the persisted ID. Delivery remains at least once. A real OpenAgentInbox destination must durably deduplicate before accepting. No bridge, credentials or live external notification was provisioned.

**Disagree with unframed key concatenation.** The key hashes a versioned JSON tuple of source including bridge port, durable alert sequence, rule version, recipient, seat, since and state. SHA-256 was already available and BLAKE3 was absent from the offline dependency set. Tuple encoding avoids ambiguous boundaries. Version and negotiate the identity format with the destination before changing it. Never regenerate queued IDs after a crash.

**Agree on Git safety.** Keep Git read-only with optional locks disabled, hooks and FSMonitor disabled, prompts suppressed and lazy fetching disabled. Do not introduce an index writer. Evaluate gix only for object and ref reads after differential checks across sparse, worktree, SHA-256 and index-v4 fixtures.

## What still blocks beta

- A managed non-root runner with host lease, Unix sockets, SOCK_DIAG, real tmux and native Apple Silicon tests. Local testing used isolated, unprivileged disk staging. The gate script now runs both test schedules, the live Linux diagnostic, contract inventory and enforced CPU threshold.
- The 13 unmapped fixtures concern agreement, hosts, offline state, paths, repository harnesses and summaries, refused rewrites, runners, PR ages, reader permissions, sources, store recovery and worktrees. See docs/contracts.tsv. The inventory gate is a lower bound on coverage.
- Device enrollment and reader pairing, legacy activity and permission parity, GitHub App and GraphQL synchronization, full OpenAgentInbox qualification, native macOS socket collection, production-scale storage testing and signed release activation remain incomplete. The GitHub endpoint still returns an empty list.
- No system installation, production trust key, OIDC registration, Apple signing or notarization, protected GitHub release, Nonlinear profile or rollback rehearsal. Keep the production block. The previous review is retained in docs/history/alpha4.md for context. The current report supersedes earlier results.
