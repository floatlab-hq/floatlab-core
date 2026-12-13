# flzfs

`flzfs` manages local ZFS snapshots and replicates dataset trees over OpenSSH. It works without a FloatLab installation. Run the following commands from the repository root to install the binary.

```sh
go build -o /tmp/flzfs ./cmd/flzfs
sudo install -m 0755 /tmp/flzfs /usr/local/bin/flzfs
```

## Commands

```sh
flzfs send tank/data backup.example.com:backups/data
flzfs recv reader@host.example.com:data/photos tank/photos
flzfs snap tank/data
flzfs snap tank/data --label before-upgrade
flzfs list tank/data
flzfs remove tank/data@user-20261213-120000-before-upgrade
flzfs service --config /etc/flzfs.toml
```

Use the full name from `list` for removal. The manual snapshot commands operate on one local dataset. Manual names begin with `user-` and default to the label `manual`. Automatic pruning and replication skip them. Removal refuses holds, clones and FloatLab protection metadata.

## Replication

**All sends, pulls and scheduled transfers include descendants.** A fresh automated point uses one recursive ZFS snapshot. The newest `fl-XXXXXX` point is reusable for six seconds when it covers every source member in the same transaction. The timestamp format follows [RFD-0008](../../rfd/rfd-0008.md).

The receiver creates missing datasets read-only and unmounted. The destination parent must exist. Each source path maps to the same relative path beneath the destination. Incrementals require a matching destination tip by GUID. Existing matching datasets keep their settings. Conflicting history stops replication. Destination-only children are preserved.

Each dataset transfers independently, parent first, including managed intermediate snapshots. The tree can be partially updated after interruption. Run the same command again to resume and verify each member. Invalid or unverifiable saved tokens are preserved for inspection. No forced rollback or destination replacement is performed.

The source keeps a ZFS hold per destination on the last verified point and transfer holds for interrupted streams. Use consistent SSH aliases and local hostnames across runs. Review `zfs holds` before retiring a destination. Removing a job from the configuration does not release holds.

### Permissions

Run as a user with ZFS access and write access to `/run/floatlab/backup-locks`, normally root. The remote host needs ZFS on the SSH command path and a noninteractive login. Configure the username, port, key and any aliases in the executing account's OpenSSH configuration. Verify and record the host key in advance. Unknown host keys are rejected.

The source account needs permission to list, snapshot, send, hold and release throughout the tree, including on remote pulls. The receiving account needs access to list datasets, inspect receive state, receive streams and set initial dataset properties. Local pruning and manual removal additionally need snapshot destruction privileges. Use one writer per destination tree.

## Scheduler

Copy [flzfs.toml](flzfs.toml), edit its paths and SSH hosts, then install the [systemd unit](flzfs.service).

```sh
sudo install -m 0600 cmd/flzfs/flzfs.toml /etc/flzfs.toml
sudoedit /etc/flzfs.toml
sudo install -m 0644 cmd/flzfs/flzfs.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now flzfs.service
sudo journalctl -fu flzfs.service
```

Each table names a job. `dataset` is always local. Choose at most one of `source` (pull) and `dest` (push). Both directions require a separate `freq` interval such as `15m` or `1h`. Standalone snapshot jobs omit all three replication fields.

The optional `snapshot` policy applies only to local data. A local-only job captures and prunes one dataset. A push job captures and prunes the local source tree. A pull job prunes the local members of a verified transfer and never schedules destination-only snapshots. Without a policy, no history is pruned. Configure retention on the remote host separately.

Policies use space-separated `interval/keep` tiers. For example, `h/48 d/45 mo/48` retains hourly points for 48 hours, daily points for 45 days and monthly points for 48 months. Units are `m`, `h`, `d`, `w`, `mo` and `y`. The earliest available managed point in each UTC bucket is retained within the elapsed window, along with the latest point and protected snapshots.

The foreground service validates the whole file, then runs at UTC minute boundaries. It shares a capture across simultaneous pushes from one dataset, skips overlapping runs, and retries failed jobs at their next scheduled interval. Restart the service after configuration changes.

## Tests

```sh
go test -race ./pkg/zfsbackup/... ./cmd/flzfs/...
tests/zfsbackup/ci.sh
```

The second command runs the [disposable Ubuntu VM harness](../../tests/zfsbackup/e2e.sh) adapted from [modd-zfs-backup](https://github.com/moddengine/modd-zfs-backup/tree/017f918). It needs an amd64 Linux KVM host with system libvirt, its default storage pool, virt-install, cloud-localds, QEMU, SSH, jq, curl, ShellCheck and Go. Reserve the `flzfs-e2e` VM and network names and the 192.168.248.0/24 test subnet. Artifacts and the verified base image are cached under `$XDG_CACHE_HOME/floatlab/flzfs-e2e` (defaults to `~/.cache/floatlab/flzfs-e2e`). Use `KEEP_VM=1` to retain the fixture, then `tests/zfsbackup/ci.sh rerun` or `tests/zfsbackup/e2e.sh destroy` to clean up.
