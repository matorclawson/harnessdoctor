# Inventory cutover: design candidate

This is a design for review, not a migration command or authorization to
change a running service. The existing inventory, profile and outbox remain
authoritative until a separate, permitted deployment performs the cutover.

## Safety boundary

Inventory writers accept explicit paths, and old binaries cannot be assumed
to honor a new fence. A lock at either inventory path, or the collector's
outbox lock, does not exclude every possible writer. A file symlink is replaced
by the inventory writer's rename. A directory symlink shares a lock only once
the alias is already in place. Therefore the migration must not claim safety
from those mechanisms alone.

On the current mini, all seats run as the same user. The Architect confirmed
on 14 December 2026 that no authority currently exists to durably inhibit
arbitrary same-account processes; the planned separate system user per org is
after Pomar v0.1.0. Controls within the current account are best effort and
must be described with that limit. They cannot establish the closed writer set
required by the transaction below against another same-account process. This
does not rule out continuing implementation and isolated testing, but no live
cutover may be described as satisfying that stronger precondition on the
evidence available today.

The deployment authority must first identify and stop all authorized writers,
prevent their restart and new invocations, and verify their termination. This
includes collectors, monitors, registration and discovery clients, and any
other authorized inventory editor, including clients with explicit paths or
different profiles. If that closed writer set cannot be established and held
through cutover, refuse migration. Direct manual writers or processes outside
that authority make the precondition false. A future binary's cooperative
fence cannot retroactively fence an old binary.

## Writer and restart inventory at this source head

This is a source checklist, not an inventory of deployed processes or proof
about an older binary. The deployment must validate each applicable entry and
find any additional local or external writers before it can assert a closed
set.

| Entry | Source behavior requiring coverage |
| --- | --- |
| `register` | `onboardingCommand` accepts `--config`; absent that, it may use the profile directory, `HARNESSDOCTOR_CONFIG_DIR`, or `inventoryPath`'s default. It calls `registerTarget` and `editInventory` independently of the collector outbox. |
| Collector and monitor | Their config path can be selected independently; initialization, discovery, follow and remembered pane placement can edit inventory. A stopped collector alone does not stop a standalone monitor or registration. |
| Pair/setup | `registerRunning` initializes and registers sessions via `editInventory` and `registerTarget`; pairing/setup must be inhibited too. |
| Alternate default | `inventoryPath` may select `seats.json` when `sessions.json` is absent. Both names and any explicit paths must be accounted for, including creation during a gap. |
| Pre-dispatch migration | `main` calls `migrateConfig` before most command dispatches. `migrate` can move managed files or directories and create a directory symlink; its conflict checks do not constitute the proposed cutover fence. Even a command whose main action is not an inventory edit can therefore affect path authority. Account for exceptions and configuration overrides as well as older versions. |
| Service restart | The generated macOS agent has `RunAtLoad` and `KeepAlive`; the Linux user unit has `Restart=always` and is enabled on install. With an existing pairing, `collector start` reaches `startService`: `HARNESSDOCTOR_SERVICE=foreground` runs `collectorCommand` directly; otherwise `installService` preserves an existing service file and starts it. Upgrade can restart an active service. Inhibition must cover foreground and background starts, applicable restart paths, both platforms and persisted administrator changes. |
| Other writers | Reconciliation, direct inventory edits, other versions, profiles and independently configured services are not excluded by the above source list. Each must be governed or make the closed-set condition fail. |

`editInventory` locks the supplied path plus `.lock`, and a missing inventory
is initialized. Thus moving a file away, without persistent path control, can
permit a late client to create a new inventory and lock at the old name. The
source checklist does not prove which paths are actually in use, whether an
older release behaves identically, or whether any proposed enforcement works.

### Pre-dispatch migration hazard and proposed containment

In the inspected source, `migrate` may remove a legacy duplicate lock while a
writer still holds an open descriptor to it. The isolated
`TestMigrateDuplicateLockDoesNotFenceHeldLegacyLock` demonstrates an edit
through the resulting alias proceeding under a different lock. Moving an
entire directory also permits a recreated old path to have a separate lock.

For a new release, the conservative candidate is to refuse automatic
legacy-directory migration before any mutation whenever the legacy path is a
real directory; leave both directories and lock files intact and report that
an externally fenced migration is required. Existing symlink and absent-path
cases still need validation. This is intentionally a behavior change and needs
an upgrade and operator-facing recovery path. A mere preflight checking for
duplicate lock files is insufficient: an old writer can create or open one
after the check, and a process can already hold a descriptor to an unlinked
file. Acquiring both visible locks without preventing new old-client opens also
does not establish a closed set. The proposal cannot prevent an older binary
from performing the old migration; it must be paired with the persistent
authority and restart controls above before any live transition.

Tests for an implementation must assert no directory, inventory, symlink or
lock mutation on refusal with either or both locks present, a held or unheld
lock, missing destination, and concurrent old writer attempts. They must also
cover crash/retry and distinguish an already-established valid alias from an
unexpected or broken link. No test of a new binary alone proves that an old
binary or a privileged manual writer is fenced.

An alias check must establish that the legacy directory link resolves to the
intended current directory, not merely that it resolves to some directory.
It must reject dangling links, cycles, non-directory targets and mismatched
directory identity; relative links are interpreted from the link's parent.
Even matching directory identities at one instant do not prove that the link,
its ancestors, or the target remain unchanged until use. Admission therefore
also needs an authority that prevents path replacement for the whole operation;
otherwise refuse rather than treating a successful `stat` as a fence. The
unwired refusal prototype accepts no links today, including matching ones.

This boundary must persist after maintenance ends and across reboot, not just
while the lease is held. For every still-permitted old entry point, the
deployment must enforce that its writes reach the one authoritative inventory
and the same lock, or prevent the entry point from writing at all. An old
explicit `--config` path, a cached executable, a recreated old directory, or
a restarted job can otherwise create a second authority after cutover. Merely
updating the collector service or recording a policy does not enforce this.
The deployment must enumerate these entry points and demonstrate an effective,
reboot-persistent control for each, including alternate profiles and paths. If
that cannot be proved, keep maintenance in force and do not cut over. A process
running with privileges that can bypass the control is outside its protection;
the closed writer-set and authority model must account for that process.

## Proposed transaction

1. Under the deployment authority's durable exclusive maintenance lease,
   inhibit service restart and writer admission; stop and verify all writers.
   Record the observed binary identities, paths, service configuration and
   writer-set evidence. Refuse unknown or still-running writers. The lease
   must remain effective after the migration process crashes, until recovery
   explicitly releases it.
2. Under the original inventory lock, read and validate the current inventory.
   Preserve its bytes, permissions and digest as a protected rollback input;
   preserve the profile and outbox in place. No previously captured snapshot
   substitutes for this read. Verify the destination is absent or belongs to
   this transaction; do not merge independent inventories automatically.
3. Write and sync a destination candidate and a transaction record in durable
   storage, including original and candidate digests, paths, service identity,
   generation, and intended next step. Sync parent directories after durable
   renames. Verify contents and permissions by readback. Path and filesystem
   identity checks must reject aliases or replacements that make the recorded
   paths ambiguous.
4. While the maintenance lease still excludes all writers, change the service
   configuration through the permitted deployment mechanism. Persist and
   verify the chosen inventory authority and service configuration before
   allowing a writer to start. A directory alias is only a possible option if
   its entire directory, lock identity, profile/outbox implications and every
   legacy path have been verified; it is not a required part of this design.
5. Start exactly the authorized collector and verify its process, config,
   outbox and fresh observation. Before releasing maintenance, test the
   persistent controls against late old clients at every authorized legacy
   entry point, including after a reboot in an isolated representative fixture.
   Release maintenance only after readback proves the chosen authority,
   persistent controls and restart policy. Reconciliation is a separate
   operation requiring watched runner and tmux identity continuity.

## Interruption and rollback rules

The durable record must distinguish preparation, candidate durable, service
switch intended, service switch verified, and observation verified. On any
uncertain or inconsistent state, keep admission and restart inhibited; never
infer that an unrecorded step did or did not happen from a missing process.
Recovery inspects actual path identities, hashes and service configuration,
then either completes the recorded transition or restores the original service
and inventory while the lease remains held. A crash between a side effect and
its record requires idempotent verification of both possible states. If both
inventories may have accepted writes, neither snapshot can be selected or
merged automatically. Stop and require explicit resolution.

After new writers have been admitted, rollback is a new migration: stop and
fence them, take a fresh validated snapshot, and preserve accepted changes.
Restoring the old pre-cutover snapshot would lose updates. No acceptance is
claimed until isolated fault injection covers each persisted boundary and
service-side effect, including repeated recovery, restart attempts, late old
clients after maintenance release and reboot, different paths and
cross-filesystem failure. Failed enforcement checks keep admission inhibited;
the transaction cannot be declared complete on the strength of a temporary
maintenance lease.

## Open work

Specify and verify the actual durable admission and restart authority, including
its behavior across host restart, and the persistent control on every legacy
entry point after maintenance; identify the deployed old binaries and all
authorized write paths; define the allowed service update mechanism and
transaction storage; then build isolated service/profile fixtures and exercise
the matrix. Until these conditions are met, there is no safe live cutover.
