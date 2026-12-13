package store

import (
	"context"
	"fmt"

	"github.com/floatlab/floatlab-core/pkg/zfsbackup"
)

type SendResult = zfsbackup.SendResult
type ReplicationRequest = zfsbackup.ReplicationRequest
type BackupSnapshot = zfsbackup.BackupSnapshot
type BackupState = zfsbackup.BackupState
type BackupTransport = zfsbackup.BackupTransport

var ErrInvalidResumeToken = zfsbackup.ErrInvalidResumeToken

// SendReplication requires stable node identities; callers must use Replicate.
func SendReplication(ctx context.Context, jobID, dataset, snapshot, baseSnapshot, destHost string, destPort int) (*SendResult, error) {
	return nil, fmt.Errorf("replication requires authenticated source and destination node IDs")
}
