package hostd

import (
	"context"
	"encoding/json"

	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/store"
)

func heldSnapshot(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.HeldSnapshotPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return store.HeldSnapshot(ctx, p.Dataset, p.DestNodeID)
}

func inspectReplica(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.InspectReplicaPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return store.InspectReplica(ctx, p.SourceNodeID, p.Dataset, p.Snapshot)
}
