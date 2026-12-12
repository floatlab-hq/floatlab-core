package orchestrator

import (
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
)

func buildComposeUp(stack *config.Stack) ipc.ComposeUpPayload {
	return ipc.ComposeUpPayload{
		StackID:     stack.ID,
		DatasetPath: stack.ZFSDataset,
		ComposeFile: stack.ComposeYAML,
	}
}
