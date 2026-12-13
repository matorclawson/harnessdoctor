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

The deployment authority must first identify and stop all authorized writers,
prevent their restart and new invocations, and verify their termination. This
includes collectors, monitors, registration and discovery clients, and any
other authorized inventory editor, including clients with explicit paths or
different profiles. If that closed writer set cannot be established and held
through cutover, refuse migration. Direct manual writers or processes outside
that authority make the precondition false. A future binary's cooperative
fence cannot retroactively fence an old binary.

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
   outbox and fresh observation. Release maintenance only after readback proves
   the chosen authority and restart policy. Reconciliation is a separate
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
clients, different paths and cross-filesystem failure.

## Open work

Specify and verify the actual durable admission and restart authority, including
its behavior across host restart; identify the deployed old binaries and all
authorized write paths; define the allowed service update mechanism and
transaction storage; then build isolated service/profile fixtures and exercise
the matrix. Until these conditions are met, there is no safe live cutover.
