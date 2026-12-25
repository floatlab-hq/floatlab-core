# Host OS and hostd changelog

## Unreleased

## 0.6.0

- Reconcile direct WireGuard links and host IPv6 routes for new labs. Restrict each link to its enrolled peer and withdraw routes when membership ends.
- Pair with management 0.6.0 for stack stop and teardown. Stopping a project keeps its containers, volumes and address available for restart.
- Report separate ZFS data and snapshot sizes for app storage on primary and backup hosts.
- Reject stale replication work, preserve interrupted receives when inspection is inconclusive, and verify the source snapshot before reusing a clone.
- No in-place host upgrade sources are qualified for this release.

## 0.6.0-rc.1

- Test this release candidate on a fresh installation with management 0.6.0-rc.1. No in-place upgrade from 0.5.0 is qualified.
- New labs use WireGuard links between enrolled hosts. Private stack IPv6 endpoints follow the host mesh.
- Stop and restart Compose projects while retaining their containers, volumes and addresses.
- Track ZFS data and snapshot usage separately and check replication work against the source snapshot.

## 0.5.0

- Track archive-import ownership on workload datasets so interrupted imports can safely resume or clean up.
- Report node storage and system metrics to the dashboard, and handle a missing ZFS pool on blank installer disks.
- In-place host upgrades require a qualified source version. This release has no qualified sources.

## 0.4.0

- Check the appliance ZFS pool daily and after boot. Start a scrub when no full scrub has completed in the last 30 days, leaving active or paused scans alone. Report scrub state, progress, repaired bytes, and errors to management.
- Hand workload startup over from Docker to the control plane so it can check ownership, peer containers, and LAN addresses before resuming workloads. Pair this host with management 0.4.0 for guarded startup and manual failover.
- Add host operations for moving stacks between lab nodes, inspecting registry image updates, and publishing managed Compose files atomically in project datasets.
- Retry network configuration after hotplug failures and detect dropped replication SSH sessions sooner with keepalives.
- The built-in host updater requires a qualified source version. This release has no qualified in-place upgrade sources.

## 0.3.0

- Keep appliances available when idle or with the lid closed by disabling suspend, hibernation, and automatic sleep actions.
- Persist SSH host keys across installer verification and OS trials; accept installer root public keys directly or from hosted sources through grouped SSH configuration. Installer changes require a separately published ISO.
- Create and repair explicit workload dataset mountpoints so datasets remain usable when the pool has no inherited mountpoint.
- Preserve update memory headroom on smaller hosts with a 128 MiB minimum ARC budget.
- Exercise installation, workload recovery, replication, and updates through API-driven Ginkgo appliance suites, with persistent native coverage and serial boot diagnostics.

## 0.2.0

- Bound update sandboxes to four 384 MiB services with no additional swap, explicit Go/cache budgets, and 512 MiB of extra host headroom; validate cloned-state recovery on 4 GiB appliances with measured cgroup peaks and OOM counters.
- Reserve memory for management and updates when setting the default ZFS ARC budget at boot; preserve explicitly configured ARC limits.
- Install the host daemon in the appliance command path so restricted SSH backup receivers can launch it outside systemd's service environment.
- Run appliance workload, management-update, installed host-upgrade, and multi-node acceptance with fixed 4 GiB VMs.
- Accept rqlite's leading v in reported versions when checking explicitly tested management update sources; continue rejecting unlisted versions.

## 0.1.5

- Preserve stack identifiers, operation identifiers, and severity from structured journal messages as searchable log fields so provisioning diagnostics appear in stack API log queries.
- Keep original journal messages and host identity intact; ignore malformed structured fields and avoid promoting unrelated payload fields.

## 0.1.4

- Add verified full and incremental ZFS backups over restricted, host-key-pinned lab SSH, preserving intermediate snapshots and resuming interrupted receives.
- Protect each destination's last verified recovery point with ZFS holds and `floatlab:` metadata; fence stale transfers and removal cleanup by configuration generation.
- Use RFD-0008 `fl-{short_timestamp}` automated snapshot names and overlapping time-based retention; clean removed destinations' holds and rerun source pruning.
- Restore backups through operation-owned staging, either by local clone or resumable remote transfer, with ownership and GUID checks before writable activation. Preserve backup history and reject existing destination datasets.
- Validate replication and both restore paths on three real ZFS appliances, including interrupted receive recovery, offline-source restoration, writable recovered data, and hold cleanup.

## 0.1.3

- Load the local root recovery password through native NixOS account activation from `/floatlab/system/etc/root-password.hash`, outside the immutable distro image.
- Mount persistent configuration datasets in the initrd so the recovery hash is available before account activation, without a Nix build at boot or a dependency on FloatLab, Docker, or rqlite.
- Require a separately entered and confirmed console recovery password in the installer. Persist only its hash in a root-owned, mode `0600` file; keep SSH root password login disabled.
- Verify fresh installation through the libvirt serial console, two disk-only cold boots, rejection of the FloatLab password for root, non-root hash access denial, and recovery login with Docker and rqlite stopped. Add a focused NixOS password and permissions regression test.
- Existing installations need the recovery hash provisioned separately. The updated installer fields ship with a new ISO built from this release's source; publishing the host tag alone does not publish an ISO.

## 0.1.2

- Add hostd-coordinated management upgrades with isolated recursive ZFS clone self-tests, restricted read-only IPC, durable recovery, and offline snapshot rollback.
- Stage verified OS releases on ZFS, boot one-shot UEFI trials with an independent readiness/heartbeat guard, and require explicit commitment before changing the permanent boot.
- Preserve workload datasets and Docker restart policies through recovery; clean only updater-owned obsolete datasets and downloads.
- Establish update recovery protocol 1. Older releases without this protocol require installing an update-capable baseline; Docker engine transitions remain disabled until individually qualified. Physical watchdog behavior has not been qualified.

## 0.1.1

- Publish a versioned host payload for the first offline installer release.

## 0.1.0

- Establish independent host releases and embedded version metadata.
- Report host versions through `sys.version`.
- Start the management stack from verified offline container bundles.
- Keep installed dataset setup and development file watchers free of boot ordering cycles.
