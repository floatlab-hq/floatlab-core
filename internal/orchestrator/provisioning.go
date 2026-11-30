package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
)

// Only ordinary source directories need staging. An existing managed
// child may already hold app data and cannot be renamed while mounted.
func (o *Orchestrator) newProvisionBinds(ctx context.Context, stack *config.Stack, mounts map[string]compose.Mount) (map[string]compose.Mount, error) {
	binds := make(map[string]compose.Mount)
	for dataset, mount := range mounts {
		if mount.Type == "bind" {
			binds[dataset] = mount
		}
	}
	if len(binds) == 0 {
		return nil, nil
	}

	pool, _, _ := strings.Cut(stack.ZFSDataset, "/")
	raw, err := o.pool.Execute(ctx, stack.PrimaryNodeID, "fs.dataset.list", ipc.DatasetListPayload{Parent: pool})
	if err != nil {
		return nil, err
	}
	var existing ipc.DatasetListResult
	if err := json.Unmarshal(raw, &existing); err != nil {
		return nil, err
	}
	for _, dataset := range existing.Datasets {
		if _, requested := binds[dataset.Name]; !requested {
			continue
		}
		if dataset.Mountpoint != "/"+dataset.Name {
			return nil, fmt.Errorf("retained dataset %s has unexpected mountpoint %s", dataset.Name, dataset.Mountpoint)
		}
		delete(binds, dataset.Name)
	}
	return binds, nil
}
