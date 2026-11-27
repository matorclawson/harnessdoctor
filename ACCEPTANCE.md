# Council acceptance

## Verified in the build workspace

- Linux AMD64, Go 1.27.4, Node 24.22.3. See receipts for the local CPU and per-operation measurements. The application benchmarks isolate the reducer and the sequential publish-plus-projection path with 100 rotating IDs. The latter includes JSON serialization and Dostoevsky journal writes on the workspace filesystem.
- The classifier, usage tailer, rotation, partial records, mail adapter, delayed delivery, restart deduplication, cursor resumption, checkpoint fallback and journal privacy have executable tests. The tmux executable in the collector integration test is a deterministic fixture.
- The static frontend was exercised via the Go daemon in Chromium at 1350 × 900 and 390 × 844. System, Light and Dark use local fonts. The original pulse mark awaits the operator's approval.
- The cross-compiled ARM binaries require execution on their target machines for native acceptance.

## Operator acceptance still open

Run on a seat host with redacted Codex and Claude Code examples covering each state. Supply the deployed model windows, the tmux/socket ownership layout and the mailbox adapter contract. Record false positives, misses and time from a visible change to the browser at p50/p95/p99. In particular, validate that historical terminal text, long commands and tool-result messages do not masquerade as a fresh blocker or completed turn. Capture the actual 100-seat collector CPU and peak RSS including tmux/ps children. The 1% CPU, 50 MB RSS and five-second detection goals have no fleet receipt yet.

Measure sustained end-to-end ingestion, projection and restart on the specified 2-vCPU ARM host with a representative journal. The one-million-events/s, 64 KB per seat and sub-second reopen targets remain open. Journal indexing in the supplied upstream version depends on retained history. The collector assumes access to a single tmux server and configured log files. Multi-host aggregation and OS-separated seat identities need deployment-specific collection.

## Future joins

Use the stable seat ID and a host or organization namespace to join a future code-work topic. Each commit, review or gate event should carry a producer event ID, source timestamp, repository identity and revision. Project these streams outside Dostoevsky's generic packages. Historical joins should use time-versioned seat assignments so ownership changes preserve earlier attribution.

## Repository monitoring in 0.2.0

The integration tests use the installed Git executable to create a real repository and linked worktree, attach multiple sessions, change the working directory contents and inspect the resulting facts. Coverage includes shared checkouts, unknown repositories, GitHub branch attribution, peer counts and staleness, change history, UTC sketch rotation and crash/restart projection recovery. Repo statistics use the supplied upstream sketch implementations.

The GitHub CLI transport and decoder were exercised against controlled GraphQL responses. There was no authenticated GitHub identity in the build workspace. Live GitHub.com permissions, production peer reachability, and collection overhead across the operator’s actual repositories remain deployment acceptance items. Remote worktrees refer to registered non-prunable worktrees of clones discovered by participating monitors. Other hosts and unobserved clones are outside these counts.

## Canonical HTML routes in 0.2.1

The browser test opens all seven page types directly with JavaScript disabled. It verifies a fresh document on navigation, worktree refresh, Back/Forward, shared search, legacy bookmark migration and real HTTP 404s. The Go route test also checks first-response titles, resource headings, JSON snapshot decoding, canonical redirects and query preservation. Browser-only controls such as live updates, charts and appearance selection enhance the HTML snapshot. Retired sessions and resources outside the current inventory return 404.

## First-run workflows in 0.3.0

Tested a fresh per-user installation and reinstall, daemon startup with an empty inventory, offline and HTTP discovery, registration of both supported harness types, idempotent retries, live inventory reload, and reading the observed session status after restarting. The integration check used deterministic tmux responses. Concurrent writes and preservation of legacy inventory settings were also exercised under Go’s race detector. Chromium exercised the harness selector, mobile width, and direct HTML onboarding with JavaScript disabled. The GitHub publication workflow awaits its first run in the public repository.

## Split collector candidate, 0.4.0

On Linux AMD64, Go vet and the race suite passed. The integration tests cover token use and expiry, CSRF, Host checks, unapproved and revoked devices, signature/body mismatch, replay across server restarts, a crash between journal append and acknowledgment, ordered recovery, session and sketch restoration after journal trimming, and outbox loss counters. Chromium exercised owner login, pairing, approval and revocation at phone width, and the existing desktop, mobile and JavaScript-disabled page flows.

A 74-pane tmux fixture continued collecting during a timed 300-second server outage. The server session journal advanced from offset 148 to 1,628 after reconnection. During the outage the collector and its reaped children used 0.70% of one Linux core, with 16.5 MiB collector peak RSS. An earlier two-second sampling build measured 1.68%. The candidate uses six-second sweeps and grouped pane captures. This is a Linux simulation using the actual binaries, HTTP, signing and journals. Repeat the resource test with real Codex and Claude Code sessions, usage logs and repositories on the Apple silicon host. The execution environment denied creation of a live tmux server socket. Tailscale routing and GitHub credentials on the server host also need field acceptance.

The UI lock was supplied by the build host. Its 107 package publication dates pass the 14-day cutoff. SHA-512 entries cover 101 tarballs and the remaining six packages are bundled by an integrity-checked parent. For Linux verification, five native tarballs were added to the supplied Mac cache after checking their digests against the same lock. The test installs with scripts disabled. The Go binary cross-compiles for Linux AMD64, Linux ARM64 and Apple silicon.
