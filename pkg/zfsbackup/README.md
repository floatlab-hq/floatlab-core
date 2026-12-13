# zfsbackup

Use `Manager{}` for standalone snapshot management and recursive backups. Its zero value uses the system clock, per-dataset file locks, local ZFS and OpenSSH. Tests can inject the clock, locking and command executor.

```go
remote, err := zfsbackup.Remote("backup.example.com:backups/photos")
if err != nil {
    return err
}
manager := zfsbackup.Manager{}
result, err := manager.Replicate(ctx, zfsbackup.Endpoint{Dataset: "tank/photos"}, remote, nil)
if err != nil {
    return err
}
log.Printf("verified %d datasets, %d bytes", len(result.Datasets), result.BytesSent)
```

Pass a point from `Capture` when several pushes share one scheduled capture. A recursive point must exist in the same creation transaction across the source tree. Each descendant has its own incremental base, receive token, GUID verification and holds. `TreeResult.Datasets` identifies the local members of the verified tree for pruning. A transfer can commit some members before another fails. Retry the same operation to resume or catch up.

`ParseSnapshotPolicy`, `SnapshotDue` and `RetainedSnapshots` implement FloatLab's UTC retention windows. `Manager.Prune` acts on one local dataset and preserves manual, held and cloned snapshots.

The lower-level `ReplicateBackup` function operates on the dataset selected by a `BackupTransport`. The [cluster adapter](../store/README.md) retains its per-mount scheduling, restricted SSH protocol, metadata, and generation fences. Only [flzfs](../../cmd/flzfs/README.md) walks the source tree automatically.
