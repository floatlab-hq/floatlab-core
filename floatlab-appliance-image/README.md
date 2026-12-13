# FloatLab immutable appliance image

The installer boots a squashfs-backed NixOS ISO. Installed appliances boot a native ZFS root through ZFSBootMenu, discarding ordinary OS writes between boots. Persistent appliance state lives under `floatlab/system`. Existing alpha installations require reinstalling; there is no partition migration.

## Boot design

The live ISO keeps its compressed squashfs and ephemeral writable root. Installed disks contain a 512 MiB EFI partition and a ZFS partition using the remaining space. Every disk receives the fixed-hash ZFSBootMenu 3.1.0 EFI executable at `EFI/BOOT/BOOTX64.EFI`, configured for the appliance host ID, strict pool import, a five-second menu, and serial console. Secure Boot must be disabled.

Installation verifies and unpacks a native NixOS root archive once into `floatlab/os/{version}`, registers its Nix store, takes `@base`, and makes the version read-only. `floatlab/os/current` is a read-only clone of that snapshot and the pool's default `bootfs`. ZFSBootMenu reads its `/boot/vmlinuz` and `/boot/initramfs` directly. The installed initrd imports the pool without forcing, checks the pristine origin, destroys the previous unmounted `floatlab/os/live`, and recreates it directly from the same version snapshot before mounting it as `/`. Version datasets and `live` are hidden from the normal boot menu. Unexpected snapshots, dependent clones, or a mounted `live` stop boot into recovery rather than trigger recursive destruction.

The pool uses `compatibility=openzfs-2.3-linux`, supported by both the bundled bootloader and appliance OpenZFS. Do not enable newer pool features without updating and validating the bootloader. Hostd coordinates image staging, one-shot `next` boots, independent timed recovery, explicit commitment, and reference-safe cleanup. Activation requires an update-capable baseline and a release-qualified Docker upgrade/fallback pair; the qualification list is empty until appliance testing establishes support. See the [RFD-0013: Host and OS Self-Updates](../rfd/rfd-0013.md) and [RFD-0011: Management Stack Self-Updates](../rfd/rfd-0011.md) for the transaction and acceptance requirements. Automatic OS commitment is intentionally unsupported.

Both environments use the existing ordered systemd pipeline:

1. `floatlab-zfs-import.service` discovers and imports `floatlab` without forcing an import.
2. `floatlab-datasets.service` creates and mounts:
   - `floatlab/system` at `/floatlab/system`
   - `floatlab/system/etc`
   - `floatlab/system/docker`
   - `floatlab/system/db`
   - `floatlab/system/metrics`
   - `floatlab/system/logs`
   - `floatlab/system/updates` for durable recovery records
   - `floatlab/system/management` and its rqlite, Raft, metrics, and logs children
3. `floatlab-network-config.service` runs `floatlab-hostd network init` after dataset mounting.
4. Hostd reconciles bridge/bond topology and static settings from `/floatlab/system/etc/network.toml`; systemd-networkd handles only DHCP on `floatlab-lan`.
5. Docker starts with `/floatlab/system/docker` as its persistent data root.
6. The bundled `docker-compose.yml` is copied only when the persistent copy is absent, and the image's locally built control-plane image is loaded into Docker.
7. `floatlab-hostd.service` starts the native host daemon, creates its Unix sockets, and reconciles pending update recovery. On installed trial boots, an independent recovery guard is armed before networking, Docker, and hostd.
8. After update reconciliation authorizes startup, `floatlab-core-stack.service` starts rqlite, VictoriaMetrics, VictoriaLogs, and the control plane with `docker compose up -d`. Uncommitted updates keep Docker restart policies suppressed.
9. Hostd forwards host, kernel, and Docker journal entries to VictoriaLogs over its loopback-only HTTP endpoint. It batches entries and advances a cursor in `/run/floatlab` only after successful delivery, retrying when VictoriaLogs is unavailable. Journal storage is ephemeral and capped at 256 MiB; retries can duplicate an acknowledged batch if checkpointing is interrupted.

The production ISO shares the trimmed kernel and networking/storage support with the installed appliance, with separate initrds and root layouts. Docker, Compose and the bundled control-plane image live only in the installed OS archive, outside the live SquashFS. Test hosts boot this same installer and reboot into the installed appliance; there is no separately provisioned development ISO.

The live ISOs omit Git, the bundled Nixpkgs source tree and the generic NixOS install/rebuild tools. Nix remains available for temporary tools, for example `nix-shell -p tcpdump smartmontools`. The first use downloads Nixpkgs expressions from the NixOS 26.05 channel; missing packages require Internet access, consume the live environment's RAM-backed writable storage, and disappear after reboot. The installed appliance retains `gitMinimal`.

Before final verification, `floatlab-installer-root.service` creates a writable `floatlab/os/installer` clone of the pristine version snapshot and mounts it at `/run/floatlab-installer/root`. A private mount boundary keeps this temporary mount out of other services' namespaces. The live systemd manager supervises Docker using `RootDirectory` and a private mount namespace so container creation and exec-based health checks both switch roots correctly. Hostd and the core-stack commands use chroot with the installed executables. The runtime shares devices, kernel interfaces, persistent `/floatlab` storage and selected sockets with the live host; its own `/run/current-system` continues to select the installed system. Docker's installer configuration disables live restore so containers cannot outlive daemon shutdown. Hostd explicitly communicates with live systemd through the shared runtime sockets. On failure or reboot, the dependent services stop before the clone is unmounted and destroyed. Cleanup only destroys an unmounted clone owned by the same systemd invocation. A reboot into the installed appliance still creates its ordinary fresh `os/live` clone.

Installer verification persists the live SSH host keys under `/floatlab/system/etc/ssh`. Verification, installed boots and OS upgrades use this same identity so lab replication trust survives root recreation. Booting installer media with an existing pool retains its persisted keys.

Firmware is selected from wired-network and storage drivers, with Intel and AMD CPU microcode retained. Wi-Fi, Bluetooth, audio, and DVB/camera modules and firmware are omitted, along with bundled manuals and w3m. Nano is the recovery editor. Console graphics and USB keyboard support remain available.

The import service deliberately does **not** use `zpool import -f`. A pool that appears active elsewhere should fail into maintenance, not risk simultaneous writers.

## Requirements

Build host:

- Linux x86-64
- Nix with flakes enabled
- Approximately 10–20 GB free for the Nix store and ISO build
- libvirt/KVM and `virt-install` for the fast test harness

Enable flakes in `~/.config/nix/nix.conf` or `/etc/nix/nix.conf`:

```ini
experimental-features = nix-command flakes
```

## Build the ISO

```bash
./scripts/build-iso.sh
```

The ISO is produced under:

```text
result/iso/floatlab-installer-{version}.iso
```

`version` is the `iso-v` tag pointing at HEAD, or the short Git commit hash when HEAD
has no ISO tag. Tags must be present locally (fetch tags first in shallow CI checkouts).
Uncommitted changes retain HEAD's version. Set `FLOATLAB_INSTALLER_VERSION` to
override the version explicitly; the release workflow uses the triggering tag.

The helper builds a local host payload and management image and bundles sidecars.
It requires Go, Docker (with a running daemon), and registry access while
building; installation and subsequent boots require no registry access.
Set `FLOATLAB_ISO_BUNDLE` to a prepared release bundle to consume published
artifacts instead. Direct `nix build .#iso --impure` requires that variable.

## Tagged releases

The repository publishes three independent release streams after shared CI:

| Tag | Artifacts |
| --- | --- |
| `host-v0.1.0` | Host OS archive containing hostd, ZFSBootMenu, host manifest and checksums |
| `manage-v0.1.0` | Backend/UI image on GHCR and Docker Hub, four CLI binaries, management manifest and checksums |
| `iso-v0.1.0` | Offline ISO, installation manifest and checksums |

Prerelease suffixes such as `manage-v0.1.0-rc.1` are supported. Plain `v` tags
no longer trigger publication. Component numbers advance independently.
Internal service and executable names remain `floatlab-control`.

Configure GitHub secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN`, and repository
variable `DOCKERHUB_NAMESPACE` (a secret with that name is also supported). The token must permit pushing to that namespace.
GHCR uses `GITHUB_TOKEN` with package-write permission. Management builds once
and checks the homepage, JavaScript, CSS and versioned API against the pinned
rqlite image. The check verifies rqlite's running version. Publication records
each registry's digest, checks that the image IDs agree and rejects a manifest
whose rqlite pin differs from the one tested.
There is no mutable `latest` tag. A failed push can leave one registry populated;
retry the failed release workflow before consuming its artifacts.

Maintain `CHANGELOG-host.md` and `CHANGELOG-manage.md` at the repository root.
A host/manage tag requires a matching `## X.Y.Z` entry; its body becomes the
GitHub release notes. CLI versions follow management releases.

Publish host and management first. Then, from the repository root, populate the
ISO lock using GitHub CLI authentication, Go and Docker Buildx:

```bash
go run ./scripts/release lock --host host-v0.1.0 --manage manage-v0.1.0
```

Commit `releases/iso.lock.json` before creating an `iso-v` tag. The lock command
downloads both manifests and checks the host range, image identities and sidecar
pins. The three sidecars must match the selected management manifest exactly.
When changing a sidecar, set its candidate tag and digest in `sidecars` before
building management. For rqlite, update `releases/rqlite-compatibility.json`
only after qualifying each advertised source. After publication, regenerate
the ISO lock and run `go run ./scripts/release validate-lock`.

The ISO workflow downloads the locked artifacts, verifies their hashes and
compatibility, saves all four container images, and builds only the installer
and live environment. It selects the host's pinned Nixpkgs revision and rejects
a live kernel that differs from the released host kernel. Host and management
are never rebuilt by the ISO release job. The installer persists verified image
archives and stable local image tags, then loads them without pulling.
The OS dataset uses the host version; ISO and management versions are separate
fields in the installation manifest.

Bundle assembly derives each install-time image ID from the saved image's
configuration bytes, independent of the build daemon's image store. Before
publication, CI compares the embedded manifest with the release copy and
verifies the total size and all eight payload checksums, including the host
archive and EFI file. It checks all four image IDs, Linux/amd64 configurations,
archive tags and Compose references. Any mismatch fails the release before
upload. To run the same check locally, install Go and `xorriso` and run

```bash
go run ./scripts/release verify-iso /path/to/floatlab-installer.iso --manifest /path/to/floatlab-manifest.json
```

Omit `--manifest` to check only against the embedded manifest.

Management's host range lives in `pkg/release/compatibility.json`. The minimum is
inclusive, maximum exclusive. Hostd's Unix-socket `sys.version` command reports
`host_version` and `git_commit` from its running binary. Management checks each
registered host at startup and every 30 seconds. Incompatible, unavailable or
unrecognised versions raise one advisory alert per node and resolve on recovery.
Management, migrations, host operations and readiness continue normally. ISO
publication rejects incompatible host/manage combinations. An installation
pairing does not establish support for an in-place update. See the
[release readiness review](../plans/RELEASE_READINESS.md) and
[update and rollback instructions](../README.md#appliance-updates).

## Console installation

The production ISO runs the Bubble Tea `install-tui` on the appliance screen and
serial console. Both open disk selection automatically; the first console to
preview a disk layout claims the single installation session. The TUI launches `install-service` and exchanges newline-delimited JSON
through stdin/stdout; service diagnostics go to a private temporary log.

The local screen uses kmscon with Pango software rendering, IBM Plex Mono at
16 pixels, FloatLab Braille for evenly spaced round dots, and Unifont for other Unicode. The ISO enables kernel mode
setting for this display. The serial console remains available independently;
its font is selected by the connecting terminal. For a VM preview using the
same display configuration, run `./scripts/dev-installer-vm.sh` from the repository
root and open [the localhost viewer](http://127.0.0.1:6080/vnc.html?autoconnect=1&resize=scale).
See the [developer guide](DEVELOPMENT.md#preview-the-iso-display-in-a-local-vm)
for the edit/rebuild loop and cache locations.

1. Select disks with checkboxes. Rows show the disk name, manufacturer, model,
   capacity, and existing partitions. Arrow navigation stops at the ends with Next
   as the final item. One disk generates a single-disk pool command;
   multiple disks generate a mirror. Next previews the layout; Customise zpool beneath the previewed command
   opens the full command editor for raidz or other vdev layouts. The bordered multiline editor groups the pool name, options, and
   topology into three lines. Enter inserts a newline; Ctrl+S validates and previews.
   The service parses arguments without a shell and dry-runs against whole
   disks. Inspect the rewritten command, then choose Erase All and continue
   to confirm. No typed phrase is required.
2. Installation starts immediately while you enter host and network settings.
   Timezone starts unselected and must be chosen explicitly, including UTC. In the
   searchable list, Enter selects and Esc returns; there are no Back/Next buttons. Select DHCP or Static with the
   radio buttons. Static addressing fields appear only for Static. The service
   validates these settings before opening the separate administrator account step.
   Each disk receives a 512 MiB UEFI partition and a ZFS partition using the
   remaining space. Disk validation reserves space for the unpacked OS plus
   at least 16 GiB of data. The service repeats the dry-run against the actual
   ZFS partitions before creating the pool. It copies and verifies the OS once
   into ZFS and installs each UEFI bootloader.
3. Account credentials validate before advancing. Enter and confirm a separate
   console recovery password for the local `root` account. Only its bcrypt hash is
   saved, in the root-owned, mode `0600` file
   `/floatlab/system/etc/root-password.hash`, outside the distro image.
   The persistent configuration datasets mount in the initrd before NixOS account
   activation reads `users.users.root.hashedPasswordFile`; no Nix build runs at boot.
   SSH root password login remains disabled. Console recovery does not depend on
   FloatLab, rqlite, or TOTP. The persisted hash is authoritative after reboot;
   change that file to rotate recovery credentials, rather than using `passwd` alone.
   The same screen offers TOTP
   Yes/No; if enabled, scan the compact theme-colored QR or enter its manual
   secret when NTP is synchronized. Verify the code and save the ten single-use
   recovery codes before reviewing host, network, and account settings and choosing
   Finish. Review does not repeat the disks’ old partitions or the pool command.
   Copy bytes and speed disappear when copying completes; installation progress remains. If copying finishes first, installation waits
   for valid configuration before applying settings and verifying the stack.
4. Success shows a 30-second reboot countdown. Choose Reboot to reboot immediately. Failure remains visible without a countdown;
   reboot manually after inspecting the error. There is no quit action or in-place
   installation retry.

The header shows the selected 18 × 7 compact Braille logo with FloatLab Installer beneath it. Content is centered
in a bounded column, with aligned tables on wider terminals and stacked fields on
compact consoles. The compact footer shows activity, progress, copied bytes and
transfer speed. Back/Next actions sit two blank lines below the content, and
unavailable Back actions are hidden. Keyboard help sits one row above the bottom. Copying
accounts for most progress; other operations indicate activity and milestones.

Installation requires x86-64 UEFI with Secure Boot disabled. Container images
are bundled in the ISO; installation and installed boots work without Internet access. On an
unexpected frontend disconnect, the service finishes the active operation, cleans
up, and stops before starting the next installation stage. Inspect partial disks
before reinstalling; destructive work is never replayed automatically.

### Try the TUI without installing

Run these commands from the repository root with Go installed:

```bash
go build -o /tmp/floatlab-install-service-mock ./cmd/install-service-mock
go run ./cmd/install-tui --mock --service /tmp/floatlab-install-service-mock
```

See the [installer developer guide](DEVELOPMENT.md) for UI controls, mock scenarios,
and development checks. To build standalone executables together:

```bash
go build -o /tmp/floatlab-installer/ ./cmd/install-tui ./cmd/install-service-mock
/tmp/floatlab-installer/install-tui --mock
/tmp/floatlab-installer/install-tui --mock --scenario rejected-config --step-delay 100ms
```

Mock scenarios: `success`, `delayed-config`, `rejected-config`, `failure`, and
`cancellation`. All use the real session protocol and simulated disks. Pool dry-runs
always validate; configuration validation and TOTP enrollment still work. Reboot
exits the mock instead of rebooting the host. `--service` selects a service executable.

The real and mock service protocols and lifecycle checks are covered by Go tests:

```bash
go test -race ./internal/installer ./internal/installtui
```

Settings, identity, credential encryption key, and checkpoints persist under
`/floatlab/system/etc`. Administrator bootstrap files contain a password hash and
encrypted TOTP secret; startup imports them without resetting existing accounts
and removes the credential file. TOTP login requires `totp_code` or a single-use
`recovery_code` at `/api/v1/auth/token`; the CLI prompts for the second factor.
Existing installations bypass the wizard and retain their persistent Compose file.

Run the real UEFI console and disk-only boot tests (including each mirror member
alone) outside the Nix build sandbox. The guest network blocks Internet access
during installation and disk-only boots:

```console
nix run .#installer-test -- --iso /absolute/path/to/floatlab.iso
```

The disk-only tests boot each layout twice, check that OS markers disappear while persistent markers remain, and verify the pristine snapshot GUID stays unchanged.

Use `--disks 1` or `--disks 2` for one layout and `--keep` to retain disposable
qcow2 disks and serial logs. The driver uses KVM when available and TCG otherwise.

Run the extended pre-merge checks against the same production ISO:

```console
nix run .#installer-test -- --iso /absolute/path/to/floatlab.iso --disks 1 --before-storage
nix run .#installer-test -- --iso /absolute/path/to/floatlab.iso --disks 1 --failures --static --timezone Australia/Melbourne
nix run .#installer-test -- --iso /absolute/path/to/floatlab.iso --disks 2 --totp --timezone Australia/Melbourne --cli /absolute/path/to/floatlab
```

`--before-storage` kills the worker at its first wipe command and checks that
restarting the installer does not change disk partitions. `--failures` injects
a bootloader failure and checks that the failure remains visible until manual
reboot. `--static` uses `10.0.2.20`
on QEMU's isolated user network. `--totp` waits for NTP synchronization, enrolls
an authenticator, checks replay rejection and recovery-code persistence across
all mirror boots, and verifies that repeated bootstrap cannot reset credentials
or restore a consumed recovery code. Supply `--cli` with the compiled CLI to
exercise interactive login against the installed appliance. These tests modify
only disposable VM disks.

ZFS-root validation completed on 2026-10-14 on x86-64 Linux with KVM.
Fresh single-disk installation with static IPv4 and Melbourne timezone passed
both disk-only boots. Mirrored installation passed two boots with both disks,
two with the first member alone, and two with the second member alone.
All eight installed boots verified a fresh `live` root, discarded OS writes,
persistent settings and administrator login, unchanged pristine snapshot GUIDs,
and local management, metrics, and log service health. Go race tests and vet,
normal Git-based Nix boot configuration, clone lifecycle, isolated EFI editor,
and image-trimming checks passed. Physical hardware and the extended TOTP and
interruption VM scenarios were not rerun for this layout.

The previous three-partition production ISO was validated on 2026-10-12 on x86-64 Linux with KVM. Those results predate the ZFS-root layout described above.
The three extended scenarios passed, including disk-only single-disk boot,
both mirror members together and each member alone, unchanged node UUIDs,
persisted hostnames and Melbourne timezone, static IPv4, management/service
health, administrator and interactive CLI login, TOTP replay rejection,
recovery-code consumption across reboots, repeated bootstrap without credential
reset, existing-installation bypass, console reconnection, interruptions before
and after the storage checkpoint, unavailable NTP, failed registry pulls and
successful retry, and cancellation of the automatic reboot countdown.
The previous ISO build and effective boot-configuration check passed, as did the existing
host-network VM regression, 129 installer/control/credential Go tests, and six
CLI tests. Physical hardware validation remains separate from these VM checks.

## Unattended installation

On the Review screen, press Ctrl+E to save `floatlab-answers.toml`. The export contains
bcrypt hashes for both the FloatLab administrator password and the local root recovery
password; it contains no plaintext passwords. Files are written atomically with mode
0600. Authenticator enrollment remains interactive and cannot be cloned into answers.

Place exactly one `floatlab-*.toml` file in the boot USB's root. The installer checks
`/iso` and other partitions on that same USB, mounting extra partitions read-only.
This permits a writable answers partition beside a read-only ISO. One matching file
starts unattended installation and reboots only after successful verification. No
matching file opens the ordinary interactive installer. Multiple files or invalid
answers stop installation with diagnostics instead of choosing a disk layout arbitrarily.
An already installed appliance is never automatically reinstalled.

The format is TOML, with the same host/network settings as the interactive installer:

```toml
version = 1
command = 'zpool create floatlab /dev/disk/by-id/virtio-floatlab-zfs'
confirmation = 'ERASE ALL DATA'

[config]
node_name = 'floatlab-test'
timezone = 'UTC'
username = 'admin'
password_hash = 'REPLACE_WITH_EXPORTED_BCRYPT_HASH'
recovery_password_hash = 'REPLACE_WITH_EXPORTED_BCRYPT_HASH'

[ssh]
public_keys = ['ssh-ed25519 REPLACE_WITH_PUBLIC_KEY laptop']

[config.network]
version = 1
excluded_macs = []
bonds = []
dns_servers = ['1.1.1.1', '8.8.8.8']

[config.network.ipv4]
mode = 'dhcp'
```

The hash placeholders must be replaced; exporting from the UI creates valid bcrypt
hashes. Plaintext password fields and unknown TOML keys are rejected. Exact disk IDs,
eligibility, capacity, pool dry-run, and disk fingerprint revalidation still pass through
the same installer service as interactive installation. `confirmation` explicitly
permits erasing every disk named in `command`.

For multi-node test hosts, `[config] enable_lab = true` requires static IPv4 settings.
The installer derives the advertised HTTPS peer and rqlite addresses from that static
address and writes the installed runtime configuration. The multi-node suite creates
one independent administrator and machine identity per installation.

To run unattended installation manually from a live root console:

```bash
install-service --answers /path/to/floatlab-answers.toml --reboot
```

Omit `--reboot` to remain in the verified live installer. Hash-only installation checks
the stored administrator hash/role and recovery hash, then verifies authenticated node
health using a short-lived local token. The workload suites additionally log in with
the known test password after booting the installed OS.

## Test VMs

```bash
nix develop
just run
```

This builds the standard installer ISO and opens the interactive installation flow on
a blank UEFI disk. The minimum supported appliance has 4 GiB RAM; integration tests deliberately constrain every test VM to 3584 MiB.
Existing domains and volumes are not replaced. For unattended installation:

```bash
FLOATLAB_ANSWERS=/path/to/floatlab-answers.toml just run
```

The harness attaches private answers media labeled `FLOATLAB_ANSWERS` containing
`floatlab-answers.toml`, alongside the unchanged release ISO. It uses the same discovery
and installer as USB installation. Keep answers media private and remove it with the VM.

```bash
virsh -c qemu:///system console floatlab-dev
VM_NAME=test2 ZFS_DISK_SIZE=32G MEMORY_MB=4096 ./scripts/run-libvirt.sh
```

From the repository root, run complete workload and multi-node acceptance with:

```bash
FLOATLAB_INTEGRATION=1 go test -count=1 -timeout 12h -v ./integration
```

All appliance E2E suites, including host upgrades, use the shared unattended installer
harness. They check `/floatlab/system/etc/installed`, the installer's completed status,
the pool's `mountpoint=none`, and a disk-booted `floatlab/os/live` root. Only disposable
appliances created by the Go harness are supported.
Each suite discovers the real installer-generated node ID instead of assuming `node1`.
The installer UI/mirror tests still drive the actual interactive installer intentionally.

`just run-qemu` uses UEFI and the same optional `FLOATLAB_ANSWERS` media. Its disk and UEFI
variables persist beside `FLOATLAB_TEST_DISK`; `nix develop` provides `FLOATLAB_OVMF`.

## ZFS scrubs

Installed appliances check the `floatlab` pool daily between 03:00 and 03:30
host time and again 30–60 minutes after boot. A scrub is due when ZFS reports
no completed full scrub in the last 30 days. The service leaves active and
paused scans alone.

`GET /api/v1/storage/pools/{node_id}/floatlab` includes a `scrub` object when
OpenZFS reports a full scrub. It shows the state, progress when available, and
the repaired bytes and error count. Check the service journal with
`journalctl -u floatlab-zfs-scrub.service`.

## Host network settings

Hostd reads `/floatlab/system/etc/network.toml` at startup. A fresh installation bridges physical Ethernet adapters and obtains an IPv4 DHCP lease. DNS defaults to `1.1.1.1` and `8.8.8.8`; an empty DNS list enables DHCP-provided DNS.

```toml
version = 1
excluded_macs = []
bonds = []
dns_servers = ["1.1.1.1", "8.8.8.8"]

[ipv4]
mode = "dhcp"
```

For static addressing, use `mode = "static"` with `address`, `netmask`, and `gateway`. LACP bonds use `[[bonds]]` with `name`, `mode = "802.3ad"`, and `members` containing permanent adapter MAC addresses. The switch must have matching LACP configuration. The bridge retains its original first-adapter MAC across topology changes and uses kernel STP to prevent loops between bridged uplinks.

The management API is `/api/v1/nodes/{id}/settings/network`. GET returns the confirmed configuration, revision, effective state, and adapter inventory. PUT accepts `{ "revision": "...", "config": {...} }`, requires an administrator bearer token and `Idempotency-Key`, and returns a change ID. Poll `/changes/{change}`, then POST `/changes/{change}/confirm` before the reported deadline. POST `/changes/{change}/rollback` restores immediately. A separate systemd timer restores unconfirmed changes after 60 seconds even when hostd or the API is unavailable. Confirmation and rollback do not depend on cluster-database writes.

The host-local journal lives beside TOML in `network.toml.state/`. Invalid TOML falls back to confirmed settings when available; otherwise startup fails. Missing TOML selects bridged DHCP and archives legacy networkd files. Generated DHCP configuration lives in `/run/systemd/network`; hostd owns bridge/bond creation, static addresses, and service aliases through netlink. Udev link metadata preserves hostd ownership markers and the chosen bridge MAC during device creation.

Service pools remain in the cluster database. Set explicit `node_ids` when creating a pool; select each host's eligible default using `default_pool_id` in its network settings. A pool with one member is host-bound; several members explicitly assert a shared LAN. Allocation and takeover also check the host's primary bridge subnet. Subnet matching does not automatically enroll new members. Unresolved legacy pool membership blocks new allocation and failover until corrected through the pool API.

Service aliases are restored from cluster allocation ownership after reboot, preventing a host from blindly reclaiming an address transferred to another node. The control plane retries local ownership reconciliation after DHCP startup and daemon reconnection.

The Go VM driver runs the isolated DHCP/static, DNS, LACP, service-address,
reboot, and rollback checks. It also runs the recovery password and SSH policy
checks across two reboots.

```console
nix build .#checks.x86_64-linux.host-network .#checks.x86_64-linux.recovery-password --print-build-logs
```

QEMU uses KVM when accessible and falls back to software emulation. To run the
network check directly and keep its serial logs in a chosen directory:

```console
nix build .#checks.x86_64-linux.host-network.driver -o result-network-driver
./result-network-driver/bin/floatlab-host-network-test --logs /tmp/floatlab-network-test
```

## Important implementation choices

### Ephemeral root

The ISO retains its squashfs closure and ephemeral writable layer. Installed `/` is the disposable `floatlab/os/live` clone, rebuilt before each mount. Ordinary root writes never reach `current` or its version snapshot. `/run`, `/tmp`, journald storage, and ordinary mutable state disappear at reboot; persistent state must use the datasets under `/floatlab/system`.

The installer can resume a completed snapshot without recopying it. It discards only its own incomplete version dataset, after checking the installation identity; it never replaces an existing `current` pointing to another version. Resume checks still verify every recorded partition identity. Boot from the original ISO to resume copying. Installed shutdown uses the normal ZFS-root shutdown path, since exporting a mounted root pool is unsafe.

### Persistent network configuration

Do not replace NixOS-managed `/etc`. Persistent TOML and the recovery journal live on the FloatLab volume. Only generated bridge DHCP configuration is written to `/run/systemd/network`; physical adapters and bonds are not managed by networkd.

### Docker on ZFS

This scaffold sets Docker's `data-root` to `/floatlab/system/docker` and explicitly chooses the classic `zfs` storage driver. Validate this choice against the exact Docker version selected by Nixpkgs before production deployment. Newer Docker releases may default to the containerd image store; pinning behavior is safer than relying on automatic selection.

### Compose seeding

The ISO contains a template Compose file. It is installed only when `/floatlab/system/docker-compose.yml` is absent, allowing FloatLab to own upgrades after initial seed. Released ISOs include the verified control, rqlite, VictoriaMetrics and VictoriaLogs image archives for offline installation.

## Next implementation work

1. Verify pool-present, pool-absent and Compose-seed paths on the candidate appliance.
2. Add PXE outputs (`kernel`, `initrd`, and squashfs/root image) after the ISO path is stable.

### Installer SSH key import

The account screen optionally imports root SSH keys from one GitHub, GitLab, or
Launchpad username, or an HTTP/HTTPS URL serving OpenSSH public keys. Choose the
source with Left/Right or Space, then enter its username or URL. All returned
public keys grant root SSH access; administrator and console recovery passwords
remain required. Plain HTTP allows keys to be changed in transit, so prefer HTTPS
when available.

Keys are fetched when Finish is selected. A failed or empty import leaves the
configuration editable for retry or selecting None. Imported keys are an
installation-time snapshot: later provider changes are not synchronized. They
are stored in `/floatlab/system/etc/root-authorized-keys` and survive reboots and
OS updates. Root SSH password login remains disabled.

The answer file's optional `[ssh]` section accepts a `public_keys` array
for supplying keys directly, without a network fetch:

```toml
[ssh]
public_keys = [
  "ssh-ed25519 <base64-public-key> laptop",
  "ssh-ed25519 <base64-public-key> desktop"
]
```

These are additional configuration fields; other required installation settings
still apply. This field is not exposed in the installer UI. If a key source is
also selected, its keys are combined with the supplied keys and duplicates are
removed. Invalid keys, private keys, certificates, and authorized-key options
are rejected. All supplied keys grant root SSH access.
For hosted imports, add `source = "github"` and `reference = "username"` under
`[ssh]`. Other sources are `gitlab`, `launchpad`, and `web`; Web uses a URL as
its reference. Omit `[ssh]` when no SSH keys are needed.
Installer JSON configuration uses the same fields in a nested `ssh` object:

```json
{
  "ssh": {
    "public_keys": ["ssh-ed25519 <base64-public-key> laptop"],
    "source": "github",
    "reference": "username"
  }
}
```
