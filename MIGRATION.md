# Stopped-writer migration

Preserve the active Go deployment and its data. Test on independent copies. These operations cover different formats and are not interchangeable.

| Source | Supported action | Boundary |
|---|---|---|
| User alpha.3 service home under ac.zeo.harnessdoctor.cli | harnessdoctor migrate-paths --service server --dry-run, then repeat without --dry-run on an isolated copy. Repeat separately for collector. | Relocates an existing role with sessions.json. No automatic discovery of arbitrary host overrides. |
| Alpha.2 journal.v1 | harnessdoctor storage migrate --from FILE --history NEW_DIR --topic TOPIC | Supported topics are seat-observations, received and outbox. Validates records and imports the sender acknowledgement into a native group. |
| Go server journal.v1 | harnessdoctor storage import-go --from FILE --history NEW_DIR | Nonsegmented native Dostoevsky history. Includes all retained seat samples and the latest repository board history. Excludes legacy receipts, consumer positions, pending alerts and live device state. |
| Go telemetry | harnessdoctor import-journal --from FILE --history NEW_FILE | Transition extraction only. Preserve the original and reconcile counts, order and terminal state independently. |
| Native stopped directory | harnessdoctor storage inspect --history DIR | Checks journal structure. Cannot prove semantic parity or live service health. |

The canonical inventory wins. With no canonical inventory, the previous user location is read with a deprecation notice. Legacy server observation is memory-only and receiving is disabled during fallback. Migrate before collector writes, registration or consent changes. There is no fallback on invalid canonical data.

Stop old writers first. Review paths for collisions and external references. Migration stages private copies, verifies hashes and recognized journal files, rebases paths, separates service.log, preserves backups/alpha3 and publishes configuration last. The old source remains intact. Before the first publication the migration durably records a role-specific migration-intent.json alongside the state directory. It records the staging suffix and digests for state, optional logs and inventory. A pending intent blocks normal default-path loading. Repeat migrate-paths for that role to verify every staged or published tree, finish outstanding renames, sync parent directories and publish the inventory last. The intent is removed only after successful publication. A conflicting digest or ambiguous destination stops recovery. Inspect both copies before taking further action. Pre-intent staging debris may need manual review. There is no automatic boot-time switch, backward replay or privileged operation.

Segmented storage is an opt-in fresh-format evaluation. Use an isolated empty history and fresh receiver folder with matching peers. Do not repoint a running inventory, change peer keys in place, move the checkpoint independently or attempt a downgrade. Legacy storage inspect checks journal.v1 files and cannot certify a segmented directory. The source's stopped-writer migration targets pre-segmented user homes only.

Check the target with storage inspect, a local snapshot, the health endpoint and a cursor replay. A pre-upgrade receiver may lack source positions for already projected rows. Rehearse deduplication against original receipts before any cutover. No automatic source deletion, unit replacement, account creation or service restart occurs. Reverse-DNS role identifiers continue unchanged from alpha.3. Nonlinear must reconcile paths and any earlier labels. For recovery keep the former release and inventory together. Never point an old writer at a converted store.

## Native conversion rehearsal

Stop all writers and preserve a verified backup of the entire instance. Work from a separate copy. Never use a collector outbox as a server journal. The importer locks the source, verifies frame headers, lengths, CRC32C and contiguous offsets per supported partition, writes batches into a private sibling staging directory, reopens it and compares the ordered digest of the allowed observation fields. It checks the last board history independently and publishes by rename. Failure before publication leaves the original data intact. A hard kill can leave a staging directory. Retain it for diagnosis and retry with a fresh destination.

Keep import.json with the store. Check legacyStart and observations against the source. Rust cursor zero is the start of retained history. Do not resume old watch tokens. Historical observations include repeated states. Activity lines, account email, unknown fields and internal projection markers are excluded or refused. Only the latest rolling repository history transfers. Live Git inventory must be observed again. No automatic collector offset translation occurs. Drain and reconcile the old queues before any later switch. Unresolved acknowledgements, lost offsets or pending alerts block cutover.

## Alpha.7 receiver storage

Preserve the entire receiver folder, including paired.json, per-key devices directories, revoked identities, .nonces and .replay files, and the history directory with its sibling .receipt-layout marker. Snapshot them together with writers stopped. Never create a marker by hand. Existing unmarked segmented journals retain their original topic declarations. New segmented servers use key-v1 and new enrollment avoids slot allocation on either layout. Legacy anti-replay entries are read alongside the new journal. A partial record blocks startup. Recover from a verified consistent copy. Do not truncate, drop replay state or downgrade in place.
