# Harnessdoctor 0.7.0-alpha.8 · Qualification response 8c31

31 December 2026 · Source only · No installation, publication, signing or activation

## Decision

Keep alpha status. Requalify the exact new source on the three available native lanes, then Intel macOS. The two Linux lanes qualified the earlier d719 automatic suite. Apple Silicon needed patches. Signing, real deployment, data drain and field acceptance are independent gates. No native result transfers automatically to the new code.

## Evidence reconciliation

The supplied d719 commit was 265ffc4ef08503ad95e921abd99837163d0f4a6b. The input tree reconstructed for this change is 47f64a741aed7c37a9fa865e059ec53266b35c96, matching the report. The earlier source ZIP digest was 0802ccab761f0169e569fc147361236ff1d4c65a006b440783b064391934139c. I compared the enclosed file bytes and recorded hashes in the operator's return. All 68 entries in the revised SHA256SUMS matched, including the supplied proof JSON itself. Of 64 artifacts in the proof JSON, 63 matched and REPORT.md differed. The revised report hashes to 6261d5074eff0a914bd8833b3d8b9fcf208a2ce0bad2df55bb83337cde706d22, as recorded in the accompanying SHA256SUMS. The JSON still records cc43cd0c44c21108ef3d870019378c81893d7f5de4c143769b6575d8e3ff3de0 for the earlier report. The two ARM64 direct logs are in the revised packet and absent from the earlier proof list. Refresh the proof index before relying on the packet for attestation. Preserve the original privately. This review does not redistribute runner logs.

| Earlier d719 lane | Prior automatic outcome | Direct polling at 1 s | Direct control | Other-session misses with control |
|---|---|---|---|---|
| Linux x86-64 | 250 pass, 5 ignored in each mode. Forced diagnostic passed. | 2.093% | 0.163% | 12/30 |
| Linux ARM64 | 250 pass, 5 ignored in each mode. Forced diagnostic passed. | 3.123% | 0.247% | 12/30 |
| Apple Silicon | Unmodified compile failed. With F1 and F2 applied, 249 passed and 4 ignored per mode. Scale and path tests failed. | 2.717% | 0.163% | 11/30 |
| Intel Mac | No native runner | — | — | — |

The historical 300-second outage used simulated tmux, real elapsed time and signed delivery. Each measured run recovered 2,220 transitions. Reported CPU ranged from 0.120 to 0.123% on Linux x86-64, 0.170 to 0.180% on Linux ARM64 and 0.114 to 0.131% on patched Apple Silicon. The two-session native trial measured a different workload. Matching an already visible state could hide a missed transition. The new test requires evidence after a baseline cursor for every ID.

## Decisions by finding

| ID | Change or decision | Limit and rationale |
|---|---|---|
| F1 | Darwin SDK probe now uses TSI_S__CLOSE_WAIT. | Recompile against each Xcode SDK. The Linux build cannot validate this symbol. |
| F2 | Convert usize using u32::try_from with saturation. | Avoid unchecked truncation. Confirm socket classification and FD bounds on Macs. |
| F3 | Check the complete path including role and sessions.json for server and collector on each OS. | Keep the native macOS directory. |
| F4 | More than eight captures use numeric pane IDs and random hex labels through tmux source-file - on stdin. Keep bounded small direct calls for compatibility. Read and write concurrently under the command deadline. | Failed wide commands receive bounded small-group recovery except on timeout. A timed-out large batch reports tmux.timeout and stops that batch. No retry per pane on a wide timeout. The scale fixture tests stdin and a separate stalled 114-pane batch. A real wrapper run on Darwin remains necessary. |
| F5 | Keep one read-only control client per configured tmux server. Use an in-band list-panes -a metadata query every 450 ms while connected, alongside attached output notifications. Track pane ID, dead state, PID, window and window_activity. | The local tmux 3.5a format list documents window_activity. A window can contain several panes. Without a reliable pane token every pane in a changed window is a candidate. The polling interval is a scheduling target. Busy sweeps and network delivery add latency. |
| F6 | Measure 1, 2 and 6 second polling directly and report live client, server, receiver and collector CPU separately. | The 0.70% historical result was a six-second simulation. It cannot establish a measured Go 0.6.7 comparison or qualify faster polling. |
| F7 | Accept --outbox-bytes only for a relaying collector. Reject zero, negative, malformed and overflowing values. Apply the limit to pending reservations, retention and disk admission. Rebuild reservations at restart and free them after acknowledged delivery. | The default remains 64 MiB in Rust. Go used 16 MiB by default. For a matching explicit setting use 16777216. Reservations conservatively account for serialized payload and framing overhead. This is not a whole-directory disk quota. A full queue refuses a new batch and reports it. It preserves existing unacknowledged data. |
| F8 | Read missing user inventory from an absolute HARNESSDOCTOR_CONFIG_DIR, with sessions.json followed by seats.json. Support a private owned native collector.json there when no explicit profile or inline relay is set and the inventory is explicit or from that fallback. | Explicit options and canonical inventories take precedence. Existing alpha.3 dual reads remain. Mutating commands do not implicitly edit an old directory. Native profile schema is still required. Go keys and outstanding sender offsets need reconciliation. |
| F9 | Declined automatic trust fallback. Missing trust now explains how to resolve it through Nonlinear. | Trust is the authority for every signed bundle. Deleting the canonical key must never re-enable an obsolete or revoked key. Verify the public fingerprint against an independent approved host profile. Nonlinear can provision that approved key at /etc/ac.zeo/trust/release-trust.pub, with root ownership and no group or other write bits. Rerun upgrade --dry-run --bundle DIR. Never infer trust from a legacy pathname alone. |
| F10 | Engine, Cargo lock, web package and npm lock now agree on 0.7.0-alpha.8. | A plain 0.7.0 package would advertise a final release before qualification. The visual design and runtime UI source are unchanged. |

## Where the proposed performance model needs correction

- **Same-second writes.** A timestamp can remain equal across two writes. Recheck windows whose activity lies in or after the previous sampling second. Invalid metadata, structural change or clock reversal requests a full sample. Disconnect falls back to polling. The periodic 30-second reconciliation remains. A short-lived state between samples can still be missed. A guaranteed event ledger requires producer-side events.
- **Complexity.** The metadata pass is expected O(P) with O(P) retained stamps and one persistent client. The dirty set is ordered, so insertions cost O(log P). Capture traffic depends on changed, recently active and explicitly invalidated panes. Full classification and projection can still scan the inventory. A warm steady-state call can avoid subprocess launches without making the entire collector constant cost.
- **CPU.** Let C(t) = B + S/t + W(t), where B is background work, S is steady sweep cost and W includes workload, retries and observation-dependent writes. Dividing the one-second result by six assumes zero baseline and unchanged sweep cost. The proposed 0.35%, 0.52% and 0.45% values are extrapolations. Only compare to the original binary using identical tmux topology, cadence, durability and CPU accounting.
- **Shell timing.** The observed argument growth is compelling enough to change transport. Three measurements cannot establish an asymptotic property of every shell. The native test should include PATH wrappers and direct sockets. Processing 1,040 mock panes does not validate source-file behavior on a live tmux server.

## Native runner instructions

Use the new source ZIP and its SHA256SUMS. The older docs/Harnessdoctor-Runner-Handoff-d719.md remains the baseline checklist. Supersede its archive digest, fixed file count, findings, tool version and packaging filenames with this revision. Do not run its d719-only archive check against the new file. In the extracted tree on an approved, leased, disposable host use the managed role and pinned tools from that handoff. Set CHROME to the approved Chromium executable. Keep the designated TMPDIR short enough for a Unix socket.

```bash
HD_NATIVE_TMUX=1 make verify
```

The standard gate adds tests/cutover.py and a six-round no-notification control fixture plus one sparse change. The opt-in native stage adds three polling trials and one control trial, each 300 seconds. Run all lanes separately, recording CPU, p95 and every missing ID. For isolated reruns with the same gate environment and HD pointing to the new release executable, use the following.

```bash
python3 tests/multisession.py --fixture --rounds 6
python3 tests/multisession.py --poll --interval-ms 1000
python3 tests/multisession.py --poll --interval-ms 2000
python3 tests/multisession.py --poll --interval-ms 6000
python3 tests/multisession.py
```

The native test starts a private server and 74 sessions with one pane each. It writes only to synthetic test TTYs. It times a complete 74-row transition, checks fresh changes per ID, pane sizes, input bytes and a text canary. The control test requires the same one control client throughout. Report the distributor and version of tmux, collector plus reaped child CPU, separate persistent client and tmux server CPU, receiver CPU and nearest-rank p95. The receiver interval is held at 250 ms across runs. Each trial alternates state every ten seconds. The full control run requires all 2,220 transitions, all-row p95 below one second and collector CPU below 0.30%. Do not substitute a short fixture result. Repeat with the original two-session diagnostic, 74 staggered independent changes, malformed frames, control-client kill, wrapped PATH, sustained output and window moves. Keep the separate 0.70% outage test. The shared tests/runner_cpu.py integrates the supplied proc_pid_rusage adapter. Recalibrate on each Mac. Native mode also runs tests/real_scale.py with direct and wrapped tmux on 74, 114, 150, 190 and 260 panes.

Before promotion resolve the remaining d719 items, especially pending Go outbox drain, old identity reconciliation, mixed-architecture restart, live provider validation, notarization, host drift checks and rollback. No code here changes authorization to install or publish.

## Alpha.8 results in the isolated Linux workspace

The following results use the newly built Rust binary. The prior operator packet records a different binary and environment. These local checks do not qualify any native lane.

| Check | Result |
|---|---|
| Build | Locked release workspace build, TypeScript export and typecheck, all 11 UI tests, design token lint, source policy and 58 fixture mappings passed. Reference lists are sorted for reproducibility. |
| Serial Rust workspace | 250 passed, 1 failed, 5 ignored. Unix socket creation returned EPERM. The separate forced diagnostic lacked SOCK_DIAG. |
| Concurrent Rust workspace | First complete run after updating the capture fixture had 249 passes, two failures and five ignored. Unix socket denial plus the 100-screen mean of 27.045 ms exceeded the 5 ms threshold. Serial measured 4.946 ms. Preserve both observations. |
| Control protocol | With all output notifications suppressed, six simulated rounds delivered 444 fresh state transitions across 74 windows. A sparse follow-up changed only pane 73 and captured only pane 73. The final six-round all-row p95 was 0.804 s. This is a short protocol test at one change per second, with no real tmux server. |
| Wide capture | The 1,040-pane synthetic sweep returned the expected classifications. A deliberately stalled 114-pane batch reported timeout and made no per-pane retry storm. The older AWK test double required an stdin decoder to exercise the original sequence assertions. |
| Other integrations | Enrollment, signed relay, UI, privacy, CLI, migration, TLS, OIDC fixture, alert and crash checks passed on rerun where needed. A test read only the first stderr chunk of a split startup URL. tests/live.mjs now waits for a complete line and checks the expected origin. The corrected run passed. |
| Queue | Tests rejected invalid budgets, honored the canonical inventory, rejected an exposed fallback profile, accepted a private native profile and preserved pending data across a reduced budget. |
| Outage | A 40 s smoke test recovered 296/296 at 3.025% of one core. A separate 300.02 s run with compilation finished recovered 2,220/2,220 in order, one external startup listing and 39 in-band full listings. The latter excludes the additional metadata probes. CPU was 3.006%, failing the unchanged <0.70% gate. No native CPU or latency pass is claimed. |

The full outage started before factoring the Linux CPU reader into a shared Linux/Darwin test module. The engine binary stayed identical. The log's traceback source excerpt is displaced by this edit. The recorded assertion value and test status stand. The shorter rerun exercises the shared reader. The browser executable used for final tests came from isolated runner scratch. An initial system launcher lacked its executable.

A local attempt with tmux 3.5a could not create the private socket and returned Operation not permitted. The tests using real 74-session tmux, wrapper behavior, OS-specific SDK checks, native resource thresholds and signing remain assigned to the managed hosts. Compare the new binary and d719 under the same hardware, frequency, shell and tmux workload. Profile idle metadata processing, screen recaptures, retransmission and journal sync separately. Do not tune a gate by dropping events or weakening the sampling assertion.

The current logs are in docs/alpha8. The historical tests/*-results.txt and docs/history/alpha7.md pertain to d719.

The final concurrent repeat measured 3.178 ms for 100 screens and finished with 250 passes, one socket failure and five ignored. The 20-second rerun with the shared CPU module recovered 148/148 at 0.90%. The final repeated 1,040-pane synthetic sweep took 230 ms. None of those short tests supersedes the 300-second CPU failure.

Local unsigned binary SHA-256 was 6467053803e942d04fd033ad7b659e1982c6dfbf9abdf5495edbad10ee81b410. No executable is distributed. Apply only one of the supplied patches. The delta targets the d719 tree on draft PR 186. The cumulative version targets the original 0.6.7 snapshot.
