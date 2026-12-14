package control

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/floatlab/floatlab-core/internal/worker"
	"github.com/floatlab/floatlab-core/pkg/run"
	"github.com/go-chi/chi/v5"
)

type updateStackComposeRequest struct {
	ComposeFile         string  `json:"compose_file"`
	ExpectedComposeFile *string `json:"expected_compose_file,omitempty"`
}

func (s *Server) handleApplyStackCompose(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	stack, err := s.store.CatalogStack(ctx, id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	instance, ok := s.raft.FSM().State(id)
	failedPrimary := ok && instance.State == run.StateFailed && instance.NodeID == stack.PrimaryNodeID
	if !ok || (!run.IsStopped(instance.State) && instance.State != run.StateRunningPrimary && !failedPrimary) {
		writeError(w, http.StatusConflict, "stack must be stopped or running on its primary node")
		return
	}
	var body updateStackComposeRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if body.ComposeFile == "" {
		writeError(w, http.StatusBadRequest, "compose_file is required")
		return
	}
	previous, err := s.store.ReadStackCompose(ctx, id)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if body.ExpectedComposeFile != nil && *body.ExpectedComposeFile != previous {
		writeErrorCode(w, http.StatusConflict, "compose_changed", "the saved Compose configuration changed; reload it before applying")
		return
	}
	canonical, spec, err := validateComposeDeployment(body.ComposeFile, stack.Name)
	if err != nil {
		writeComposeValidationError(w, err)
		return
	}
	primary, secondary, err := s.checkComposeNodeUpdate(ctx, stack, spec)
	if err != nil {
		writeComposeValidationError(w, err)
		return
	}
	if secondary != stack.BackupNodeID {
		writeErrorCode(w, http.StatusConflict, "compose_placement_changed", "apply cannot change the assigned secondary")
		return
	}
	if err := s.checkComposeNetwork(ctx, id, primary, spec); err != nil {
		writeComposeValidationError(w, err)
		return
	}
	canonical, warnings := s.pinStackImages(ctx, stack.PrimaryNodeID, canonical, spec)
	opID := operationID(ctx)
	payload := worker.StackApplyPayload{
		OperationID: opID, StackID: id, NodeID: stack.PrimaryNodeID, DatasetPath: stack.ZFSDataset,
		Previous: previous, Candidate: canonical, Actor: actor(r),
		ExpectedState: instance.State, ExpectedUpdatedAt: instance.UpdatedAt,
	}
	if instance.State == run.StateRunningPrimary {
		payload.Lifecycle = run.StackStateChanged{
			StackID: id, From: instance.State, ExpectedUpdatedAt: instance.UpdatedAt,
			To: run.StateUpdating, Event: run.EventUpdateStack, Timestamp: time.Now().UTC(), NodeID: stack.PrimaryNodeID,
		}
	}
	if err := worker.EnqueueTask(ctx, s.db, "apply-"+opID, worker.TaskStackApply, id, payload); err != nil {
		writeError(w, http.StatusInternalServerError, "enqueue apply: "+err.Error())
		return
	}
	response := map[string]any{"operation_id": opID, "stack_id": id, "status": "pending"}
	if len(warnings) != 0 {
		response["image_warnings"] = warnings
	}
	writeJSON(w, http.StatusAccepted, response)
}
