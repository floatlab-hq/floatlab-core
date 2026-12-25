# Management backend, UI and CLI changelog

## Unreleased

## 0.6.0

- New labs enroll WireGuard public keys and allocate stable host IPv6 addresses. Inspect them in Lab membership or through the lab API. Existing labs keep their current transport.
- Requires a 0.6.x host. Host 0.5.0 lacks the stop operation used during stack teardown. Use a matched installation. There is no qualified in-place upgrade from 0.5.0.
- Stop a stack without removing its Docker resources. `lab delete` terminates it and retains its project and ZFS data for re-provisioning. `lab delete --purge` removes the stack and its owned data. API clients should expect `Stopped` after a stop and `Terminated` after a non-purging delete.
- Manage lab membership, networking, backups, restores, activity and alerts from the dashboard. Open a container console and inspect app data and snapshot sizes across hosts.
- Sign in with an authenticator or single-use recovery code. Review the impact of a host rollback before confirming. A changed transaction cancels the open confirmation.
- Queue manual backup jobs together after validating every selected destination. Replication history reports the original source and the worker's first start time. Recovery rejects inconsistent staged dataset trees.

## 0.6.0-rc.1

- Test this release candidate on a fresh installation with host 0.6.0-rc.1. No in-place upgrade from 0.5.0 is qualified.
- Search for hosts and apps, inspect resources and recent events in the dashboard, and switch to Table view for bulk actions and moves.
- Install catalogue apps with private IPv6 access by default. Enable External IP to publish ports on an IPv4 pool.
- Manage lab membership, WireGuard networking, backups, recovery and Compose placement from the dashboard. Sign in with an authenticator or a recovery code when two-factor authentication is enabled.
- Stop and restart stacks without removing their resources. `lab delete` retains project data for re-provisioning. `lab delete --purge` removes the stack and its owned data.

## 0.5.0

- Redesign the dashboard around nodes and their apps, with workload metrics, multi-select actions, and drag-to-move.
- Use **Add app** to install from the catalogue, restore a stack archive, or create an app with the Compose editor. Export a stopped app with its configuration and persistent data.
- Guide initial lab setup with host and DNS alerts. Configure notification delivery to messaging services, webhooks, and browsers.
- Keep dashboard sessions signed in across refreshes and support the 0.5.x host series.

## 0.4.0

- Move a running stack to another lab host from the dashboard, CLI, or API. Seed the destination while the source runs, then stop the source for the final sync. The former primary becomes a backup target, and published services get an address from the destination pool.
- Manually fail over replicated stacks after fencing the primary. Recover from the latest verified snapshot common to all writable mounts. Labs with at least three active members can transfer ownership through quorum. Two-node labs can recover under a separate stack name.
- Configure automatic image upgrades per service in the workload's **Upgrade images** tab. Patch updates are enabled by default in a configurable overnight window. A failed deployment rolls back to a pre-upgrade snapshot, including the workload data, and blocks the failed candidate from automatic retry.
- Add built-in alerts for peer reachability and network quality, Docker health and memory limits, failed operations and protection jobs, and aging recovery points. Expose ZFS scrub status through the storage API.
- Retry guarded startup after interrupted operations and prevent concurrent lifecycle, backup, and recovery operations from racing over the same workload.
- Use the project dataset's `docker-compose.yml` as the source of truth. Migration saves conflicting files under `.floatlab/compose-before-cutover-*.yml` and preserves read-only peer views. Older management binaries reject the migrated workload database.
- Recognize the 0.4.x host series. Compose writes, image upgrades, and guarded startup require the matching host release.
- Fix release checksum generation for the renamed `lab` binaries and allow retrying management publication from an existing tag.

## 0.3.0

- Complete the OpenAPI command contracts and publish standalone `lab` binaries for Linux and macOS on x64 and ARM64, with autocomplete installation for five shells.
- Connect the live dashboard to workload actions and app creation; add sortable app rows, keyboard selection, inline containers, and workload details for logs, metrics, Compose, replication, and backups.
- Keep the dashboard visible beneath the command palette, add audit events and keyboard shortcuts, and keep confirmation dialogs above the palette.
- Recover interrupted snapshot restores with durable activation checkpoints and repaired mountpoints; purge operation-owned recovery trees when deleting workload data.
- Share ownership of concurrent automated snapshot points and match replication transport incidents to the monitored resource.
- Support host versions from 0.1.0 through the 0.3.x series.

## 0.2.0

- Share modular OpenCLI command contracts across the CLI and web palette, with generated completions and coverage checks.
- Establish shared monitoring resource identities, typed evidence, and incident storage; preserve alert recurrence and protect concurrent monitoring updates.
- Support host versions from 0.1.0 through the 0.2.x series.

- Use SQLite sync protocol 1 with the pinned 3.50.4 tool to avoid its upstream protocol 2 corruption bug during incremental database growth; retain integrity checks and the last verified replica.
- Exercise alert mute expiry, backup-target metadata, and offline-source recovery configuration in appliance acceptance; send restore tests to the destination node that owns the operation.
- Add alert and alert-rule CLI/palette commands for listing, inspection, timed muting, enabling/disabling, and validated partial JSON edits, with action and resource completion.
- Add an alert silence API and preserve mute deadlines across incident notifications while evaluation and recovery continue.

- Advance update command completions through component, action, and node choices in both the web palette and interactive CLI.

- Use the uuid library for idempotency keys so command, update, backup, and restore actions work over HTTP when crypto.randomUUID is unavailable.

## 0.1.4

- Log previously silent provisioning failures with stack and node identifiers, the failing stage, dataset context where applicable, and the underlying error.
- Identify the failed network provisioning step, including pool selection, address allocation, and host service configuration.

## 0.1.3

- Add partition-tolerant lab management with node-owned workload databases and authenticated, read-only workload replicas on peers.
- Configure multiple backup destinations per managed mount through Compose, the API, CLI and dashboard; share canonical snapshots across local and backup schedules while retaining each destination independently.
- Track replication failures and recovery, expose per-node snapshot protection, and durably clean source holds when a destination or node is removed.
- Restore received backups as separately named stacks on the backup node or another lab node, without requiring the original source to be online. Verify every writable mount before provisioning and starting the new stack; retain existing workloads and backups.
- Offer received-snapshot selection and editable cached Compose configuration. File-backed project assets absent from backups are rejected; local restored clones retain their origin snapshot. Backup source migration during failover remains unsupported.
- Verify real three-node replication and local/remote restore acceptance, plus Go, race, client, CLI and UI checks.

## 0.1.2

- Add administrator update controls in the API, client, CLI, and UI, with hostd-backed progress, rollback, cleanup, and reconnect polling during management downtime.
- Add isolated management self-tests, maintenance fencing, and explicit rqlite compatibility checks. This release supports standalone rqlite 8.26.0; replicated management deployments and unlisted version transitions are rejected.
- Establish management update protocol 1; releases without this protocol require an update-capable baseline before self-update.
- Evaluate alerts with fresh resource-specific evidence, explicit recovery predicates, persistent incident identity, and retained recurrence history.

## 0.1.1

- Publish the management backend, UI and CLI for the first offline installer release.

## 0.1.0

- Establish independent manage releases and embedded version metadata.
- Publish the management image to GHCR and Docker Hub.
- Verify the built container serves the UI, JavaScript, CSS and versioned API before publishing.
- Report advisory host compatibility alerts without interrupting operations.
