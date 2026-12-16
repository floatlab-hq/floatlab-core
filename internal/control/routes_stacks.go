package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/floatlab/floatlab-core/internal/ipam"
	"github.com/floatlab/floatlab-core/internal/worker"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
)

// stackResponse matches the frontend Stack interface field names exactly.
type stackResponse struct {
	OwnerNode          string     `json:"owner_node,omitempty"`
	Replica            bool       `json:"replica"`
	Stale              bool       `json:"stale"`
	ObservedGeneration string     `json:"observed_generation,omitempty"`
	ObservedRevision   int64      `json:"observed_revision,omitempty"`
	ObservedAt         *time.Time `json:"observed_at,omitempty"`
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	State              string     `json:"state"`
	PrimaryNode        string     `json:"primary_node"`
	SecondaryNode      string     `json:"secondary_node"`
	ComposeFile        string     `json:"compose_file"`
	ImageWarnings      []string   `json:"image_warnings,omitempty"`
	DatasetPath        string     `json:"dataset_path"`
	FailoverMode       string     `json:"failover_mode"`
	AutoTriggerAfter   string     `json:"auto_trigger_after"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

func toStackResponse(st *config.Stack, fsmState string) stackResponse {
	return stackResponse{
		OwnerNode:        st.PrimaryNodeID,
		ID:               st.ID,
		Name:             st.Name,
		State:            fsmState,
		PrimaryNode:      st.PrimaryNodeID,
		SecondaryNode:    st.BackupNodeID,
		ComposeFile:      st.ComposeYAML,
		DatasetPath:      st.ZFSDataset,
		FailoverMode:     st.FailoverMode,
		AutoTriggerAfter: st.AutoTriggerAfter,
		CreatedAt:        st.CreatedAt,
		UpdatedAt:        st.UpdatedAt,
	}
}

// containerResponse matches the frontend Container interface.
type containerResponse struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	Status  string `json:"status"`
	Health  string `json:"health"`
	NodeID  string `json:"node_id"`
	StackID string `json:"stack_id"`
	Service string `json:"service"`
}

func registerStackRoutes(r chi.Router, s *Server) {
	r.With(terminalCredentials, s.requireAdminJWT, s.routeWorkloadOwner, s.idempotency).
		Get("/stacks/{id}/containers/{containerId}/terminal", s.handleStackTerminal)
	r.Group(func(r chi.Router) {
		r.Use(s.requireAdminJWT)
		r.Use(s.routeWorkloadOwner)
		r.Post("/stacks/validate", s.handleValidateStack)
	})
	r.Group(func(r chi.Router) {
		r.Use(s.requireAdminJWT)
		r.Use(s.routeWorkloadOwner)
		r.Use(s.idempotency)
		r.Get("/stacks", s.handleListStacks)
		r.Post("/stacks", s.handleCreateStack)
		r.Post("/stacks/import", s.handleImportStackArchive)
		r.Get("/stacks/{id}", s.handleGetStack)
		r.Get("/stacks/{id}/export", s.handleExportStackArchive)
		r.Put("/stacks/{id}/compose", s.handleUpdateStackCompose)
		r.Post("/stacks/{id}/compose/apply", s.handleApplyStackCompose)
		r.Get("/stacks/{id}/compose/migration", s.handlePreviewComposeMigration)
		r.Post("/stacks/{id}/compose/migration", s.handleApplyComposeMigration)
		r.Post("/stacks/{id}/start", s.handleStartStack)
		r.Post("/stacks/{id}/stop", s.handleStopStack)
		r.Post("/stacks/{id}/move", s.handleStackMove)
		r.Post("/stacks/{id}/upgrade", s.handleUpgradeStack)
		r.Post("/stacks/{id}/restart", s.handleRestartStack)
		r.Post("/stacks/{id}/restore", s.handleStackRestore)
		r.Post("/stacks/{id}/snapshots/{snapshotId}/restore", s.handleRestoreSnapshot)
		r.Delete("/stacks/{id}", s.handleDeleteStack)
		r.Get("/stacks/{id}/state", s.handleGetStackState)
		r.Get("/stacks/{id}/containers", s.handleGetStackContainers)
		r.Post("/stacks/{id}/containers/{containerId}/start", s.handleStartStackContainer)
		r.Post("/stacks/{id}/containers/{containerId}/stop", s.handleStopStackContainer)
		r.Get("/stacks/{id}/status", s.handleStackStatus)
		r.Get("/stacks/{id}/config", s.handleStackConfig)
		r.Get("/stacks/{id}/snapshots", s.handleStackSnapshots)
		r.Post("/stacks/{id}/snapshots", s.handleCreateStackSnapshot)
		r.Delete("/stacks/{id}/snapshots/{snapshotId}", s.handleDeleteStackSnapshot)
		r.Get("/stacks/{id}/alerts", s.handleStackAlerts)
		r.Get("/stacks/{id}/events", s.handleStackEvents)
		r.Post("/stacks/{id}/containers/{containerId}/exec", s.handleContainerExec)
		r.Get("/operations/{operationId}", s.handleGetOperation)
		r.Post("/internal/alerts/transition", s.handleAlertTransition)
	})
}

func (s *Server) handleListStacks(w http.ResponseWriter, r *http.Request) {
	result, err := s.stackViews(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) stackViews(ctx context.Context) ([]stackResponse, error) {
	stacks, err := s.store.ListStackCatalog(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]stackResponse, 0, len(stacks))
	for _, st := range stacks {
		var state string
		if s.raft != nil {
			if inst, ok := s.raft.FSM().State(st.ID); ok {
				state = string(inst.State)
			}
		}
		if state == string(run.StatePurged) {
			continue
		}
		if st.ComposeFile && state != string(run.StatePurging) {
			if project, err := s.store.GetStack(ctx, st.ID); err == nil {
				st = project
			}
		}
		result = append(result, toStackResponse(st, state))
	}
	return s.appendReplicaStacks(ctx, result)
}

func (s *Server) handleGetStack(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var state string
	if inst, ok := s.raft.FSM().State(id); ok {
		state = string(inst.State)
	}
	if state == string(run.StatePurged) {
		writeError(w, http.StatusNotFound, "stack was purged")
		return
	}
	load := s.store.GetStack
	if state == string(run.StatePurging) {
		load = s.store.CatalogStack
	}
	st, err := load(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toStackResponse(st, state))
}

type createStackRequest struct {
	Name          string  `json:"name"`
	Icon          string  `json:"icon,omitempty"`
	PrimaryNodeID *string `json:"primary_node,omitempty"`
	BackupNodeID  *string `json:"secondary_node,omitempty"`
	ComposeFile   string  `json:"compose_file"`
	Deployment    bool    `json:"deployment,omitempty"`
	FailoverMode  *string `json:"failover_mode,omitempty"`
	AutoTrigger   *string `json:"auto_trigger_after,omitempty"`
}

type validateStackRequest struct {
	Name        string `json:"name"`
	ComposeFile string `json:"compose_file"`
	StackID     string `json:"stack_id"`
	Deployment  bool   `json:"deployment,omitempty"`
}

func validateCompose(source, name string) (string, *compose.LifecycleSpec, error) {
	canonical, err := compose.CanonicalSource(source, name)
	if err != nil {
		return "", nil, err
	}
	spec, err := compose.ParseLifecycle(canonical, name)
	if err != nil {
		return "", nil, err
	}
	if len(spec.Extension.Nodes) == 0 {
		return "", nil, errors.New("compose: x-fl-stack.nodes requires one primary")
	}
	if _, err := spec.PrivatePorts(); err != nil {
		return "", nil, err
	}
	return canonical, spec, nil
}

func validateComposeDeployment(source, name string) (string, *compose.LifecycleSpec, error) {
	if err := compose.ValidateSingleFile(source); err != nil {
		return "", nil, err
	}
	canonical, spec, err := validateCompose(source, name)
	if err == nil {
		err = spec.ValidateDeployment()
	}
	return canonical, spec, err
}

func (s *Server) checkComposeNetwork(ctx context.Context, id, node string, spec *compose.LifecycleSpec) error {
	if !spec.HasPorts {
		return nil
	}
	if id != "" {
		reserved, err := ipam.CheckStackNetworkPool(ctx, s.db, s.hosts, id, node, spec.NetworkPool)
		if reserved || err != nil {
			return err
		}
	}
	status, err := ipam.HostStatus(ctx, s.hosts, node)
	if err != nil {
		return err
	}
	pools, err := ipam.ListPools(ctx, s.db)
	if err != nil {
		return err
	}
	pool, err := ipam.SelectPool(pools, spec.NetworkPool, status.Config.DefaultPoolID, node)
	if err != nil {
		return err
	}
	if err := ipam.EligibleOnHost(*pool, node, status); err != nil {
		return err
	}
	available, err := ipam.HasCapacity(ctx, s.db, *pool)
	if err != nil {
		return err
	}
	if !available {
		return fmt.Errorf("ipam: network pool %s is exhausted", pool.Name)
	}
	return nil
}

func (s *Server) composePlacement(ctx context.Context, extension compose.StackExtension) (primary, secondary string, err error) {
	nodes, err := s.store.ComposeNodes(ctx, extension.Nodes)
	if err != nil {
		return "", "", err
	}
	if node := nodes[extension.NodeName("primary")]; node != nil {
		primary = node.ID
	}
	if node := nodes[extension.NodeName("secondary")]; node != nil {
		secondary = node.ID
	}
	return primary, secondary, nil
}

func writeComposeValidationError(w http.ResponseWriter, err error) {
	writeErrorCode(w, http.StatusBadRequest, "compose_validation", "compose validation error: "+err.Error())
}

func checkStackNodeUpdate(stack *config.Stack, primary, secondary string) error {
	if primary != stack.PrimaryNodeID || stack.BackupNodeID != "" && secondary != stack.BackupNodeID {
		return errors.New("compose updates cannot change established node assignments")
	}
	return nil
}

func (s *Server) checkComposeNodeUpdate(ctx context.Context, stack *config.Stack, spec *compose.LifecycleSpec) (string, string, error) {
	primary, secondary, err := s.composePlacement(ctx, spec.Extension)
	if err != nil {
		return "", "", err
	}
	if err := checkStackNodeUpdate(stack, primary, secondary); err != nil {
		return "", "", err
	}
	source, err := s.store.ReadStackCompose(ctx, stack.ID)
	if err != nil {
		return "", "", err
	}
	_, policy, err := compose.ReadStackExtension(source)
	if err == nil {
		previous := policy.NodeNames("secondary")
		if len(previous) != 0 && !slices.Equal(previous, spec.Extension.NodeNames("secondary")) {
			return "", "", errors.New("compose updates cannot change established secondary assignments or priorities")
		}
	}
	return primary, secondary, nil
}

func (s *Server) handleValidateStack(w http.ResponseWriter, r *http.Request) {
	var req validateStackRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErrorCode(w, http.StatusBadRequest, "compose_validation", "invalid JSON: "+err.Error())
		return
	}
	if req.ComposeFile == "" {
		writeErrorCode(w, http.StatusBadRequest, "compose_validation", "compose_file is required")
		return
	}
	validate := validateCompose
	if req.Deployment {
		validate = validateComposeDeployment
	}
	if req.StackID != "" {
		st, err := s.store.CatalogStack(r.Context(), req.StackID)
		if err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		req.Name = st.Name
		_, spec, err := validate(req.ComposeFile, req.Name)
		if err != nil {
			writeComposeValidationError(w, err)
			return
		}
		primary, _, err := s.checkComposeNodeUpdate(r.Context(), st, spec)
		if err == nil && req.Deployment {
			err = s.checkComposeNetwork(r.Context(), st.ID, primary, spec)
		}
		if err != nil {
			writeComposeValidationError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if req.Name == "" {
		writeErrorCode(w, http.StatusBadRequest, "compose_validation", "name is required")
		return
	}
	name, err := compose.Slug(req.Name)
	if err != nil {
		writeComposeValidationError(w, err)
		return
	}
	_, spec, err := validate(req.ComposeFile, name)
	if err == nil {
		var primary string
		primary, _, err = s.composePlacement(r.Context(), spec.Extension)
		if err == nil && req.Deployment {
			err = s.checkComposeNetwork(r.Context(), "", primary, spec)
		}
	}
	if err != nil {
		writeComposeValidationError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCreateStack(w http.ResponseWriter, r *http.Request) {
	var req createStackRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if req.ComposeFile == "" {
		writeError(w, http.StatusBadRequest, "compose_file is required")
		return
	}
	name, err := compose.Slug(req.Name)
	if err != nil {
		writeComposeValidationError(w, err)
		return
	}
	validate := validateCompose
	if req.Deployment {
		validate = validateComposeDeployment
	}
	canonical, spec, err := validate(req.ComposeFile, name)
	if err != nil {
		writeComposeValidationError(w, err)
		return
	}
	primary, secondary, err := s.composePlacement(r.Context(), spec.Extension)
	if err != nil {
		writeComposeValidationError(w, err)
		return
	}
	if s.cfg != nil && s.cfg.LocalNodeID != "" && primary != s.cfg.LocalNodeID {
		writeErrorCode(w, 409, "workload_owner_mismatch", "create this stack through its owner node")
		return
	}
	if req.Deployment {
		if err := s.checkComposeNetwork(r.Context(), "", primary, spec); err != nil {
			writeComposeValidationError(w, err)
			return
		}
	}
	if req.PrimaryNodeID != nil && primary != *req.PrimaryNodeID {
		writeError(w, http.StatusBadRequest, "compose node assignments must match the request")
		return
	}
	if req.BackupNodeID != nil && secondary != *req.BackupNodeID {
		writeError(w, http.StatusBadRequest, "compose node assignments must match the request")
		return
	}
	failoverMode := spec.Extension.Failover.Mode
	if failoverMode == "" {
		failoverMode = "manual"
	}
	if req.FailoverMode != nil && failoverMode != *req.FailoverMode {
		writeError(w, http.StatusBadRequest, "compose failover settings must match the request")
		return
	}
	autoTrigger := spec.Extension.Failover.AutoTriggerAfter
	if autoTrigger == "" {
		autoTrigger = "120s"
	}
	if req.AutoTrigger != nil && autoTrigger != *req.AutoTrigger {
		writeError(w, http.StatusBadRequest, "compose failover settings must match the request")
		return
	}
	if duration, err := time.ParseDuration(autoTrigger); err != nil || duration <= 0 {
		writeComposeValidationError(w, errors.New("auto_trigger_after must be a positive duration"))
		return
	}

	pool := spec.Extension.Storage.Pool
	if pool == "" {
		pool = "floatlab"
	}
	dataset := compose.DatasetPath(pool, name)
	canonical, warnings := s.pinStackImages(r.Context(), primary, canonical, spec)

	st := &config.Stack{
		ID:               uuid.New().String(),
		Name:             name,
		Icon:             req.Icon,
		PrimaryNodeID:    primary,
		BackupNodeID:     secondary,
		ComposeYAML:      canonical,
		ZFSDataset:       dataset,
		FailoverMode:     failoverMode,
		AutoTriggerAfter: autoTrigger,
	}

	if err := s.reservePrivate(r.Context(), st.ID); err != nil {
		writeError(w, 503, err.Error())
		return
	}
	if err := s.store.CreateStack(r.Context(), st); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Kick off provisioning via Raft.
	entry := run.StackStateChanged{
		StackID:   st.ID,
		From:      run.StateIdle,
		To:        run.StateProvisioning,
		Event:     run.EventCreateStack,
		Timestamp: time.Now().UTC(),
		NodeID:    st.PrimaryNodeID,
	}
	if err := s.raft.Apply(entry, 10*time.Second); err != nil {
		writeError(w, http.StatusInternalServerError, "raft apply failed: "+err.Error())
		return
	}

	response := toStackResponse(st, string(run.StateProvisioning))
	response.ImageWarnings = warnings
	writeJSON(w, http.StatusCreated, response)
}

func (s *Server) handleUpdateStackCompose(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	st, err := s.store.CatalogStack(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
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
	if body.ExpectedComposeFile != nil {
		current, err := s.store.ReadStackCompose(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if *body.ExpectedComposeFile != current {
			writeErrorCode(w, http.StatusConflict, "compose_changed", "the saved Compose configuration changed; reload it before saving")
			return
		}
	}

	canonical, spec, err := validateCompose(body.ComposeFile, st.Name)
	if err != nil {
		writeComposeValidationError(w, err)
		return
	}
	_, secondary, err := s.checkComposeNodeUpdate(r.Context(), st, spec)
	if err != nil {
		writeComposeValidationError(w, err)
		return
	}
	canonical, warnings := s.pinStackImages(r.Context(), st.PrimaryNodeID, canonical, spec)

	if secondary != st.BackupNodeID {
		err = s.store.UpdateStackComposeAndSecondary(r.Context(), id, canonical, secondary)
	} else {
		err = s.store.UpdateStackCompose(r.Context(), id, canonical)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	st, err = s.store.GetStack(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var state string
	if inst, ok := s.raft.FSM().State(id); ok {
		state = string(inst.State)
	}
	response := toStackResponse(st, state)
	response.ImageWarnings = warnings
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleStartStack(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var warnings []string
	if tasks, err := s.db.Query(r.Context(), rqlite.Statement{SQL: `SELECT id FROM tasks WHERE stack_id=? AND type IN (?,?) AND state!='done' LIMIT 1`, Params: []interface{}{id, worker.TaskBackupRestore, worker.TaskStackArchiveImport}}); err != nil {
		writeError(w, 500, err.Error())
		return
	} else if len(tasks.Values) > 0 {
		writeError(w, 409, "import or backup restore data is incomplete; wait for recovery or remove the failed restored stack")
		return
	}
	st, err := s.store.CatalogStack(r.Context(), id)
	if errors.Is(err, config.ErrStackNotFound) {
		if instance, ok := s.raft.FSM().State(id); ok && instance.State == run.StatePurged {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		s.handleCreateAndStartStack(w, r, id, "")
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	inst, ok := s.raft.FSM().State(id)
	if !ok {
		inst = &run.StackInstance{ID: id, State: run.StateIdle}
	}
	if inst.State == run.StateExited && inst.NodeID != "" && inst.NodeID != st.PrimaryNodeID {
		writeError(w, http.StatusConflict, "stop the app on its standby host before starting it on the primary")
		return
	}
	startEvent := run.EventStartStack
	if inst.State == run.StateTerminated {
		startEvent = run.EventReprovisionStack
	} else if inst.State == run.StateFailed && (inst.PreviousState == run.StateAdding || inst.PreviousState == run.StateProvisioning) {
		startEvent = run.EventAddStack
	}
	updated, err := s.sm.Apply(r.Context(), inst, startEvent)
	if err != nil {
		if errors.Is(err, run.ErrInvalidTransition) || errors.Is(err, run.ErrTransitionInProgress) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if r.ContentLength == 0 && startEvent != run.EventAddStack {
		saved, err := s.store.GetStack(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if s.store.ProjectComposeEnabled() {
			if err := s.preflightSavedCompose(r.Context(), saved); err != nil {
				writeComposeValidationError(w, err)
				return
			}
		}
	}
	if r.ContentLength != 0 {
		var source, staging string
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-tar") {
			staging, err = os.MkdirTemp("/floatlab", ".staging-"+st.Name+"-")
			if err == nil {
				defer os.RemoveAll(staging)
				err = compose.ExtractProject(r.Body, staging)
			}
			if err == nil {
				var data []byte
				data, err = os.ReadFile(filepath.Join(staging, "docker-compose.yml"))
				source = string(data)
			}
		} else {
			var data []byte
			data, err = io.ReadAll(r.Body)
			source = string(data)
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		canonical, err := compose.CanonicalSource(source, st.Name)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		workingDir := filepath.Join("/floatlab", st.Name)
		if staging != "" {
			workingDir = staging
		}
		spec, err := compose.ParseLifecycleAt(canonical, st.Name, workingDir)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		secondary := st.BackupNodeID
		if len(spec.Extension.Nodes) > 0 {
			_, configuredSecondary, err := s.checkComposeNodeUpdate(r.Context(), st, spec)
			if err != nil {
				writeComposeValidationError(w, err)
				return
			}
			secondary = configuredSecondary
		} else {
			previousSource, readErr := s.store.ReadStackCompose(r.Context(), id)
			if readErr != nil {
				writeError(w, http.StatusConflict, readErr.Error())
				return
			}
			if _, previous, _ := compose.ReadStackExtension(previousSource); len(previous.Nodes) > 0 {
				writeComposeValidationError(w, errors.New("compose: x-fl-stack.nodes requires one primary"))
				return
			}
		}
		canonical, warnings = s.pinStackImages(r.Context(), st.PrimaryNodeID, canonical, spec)
		if staging != "" {
			projectPath, err := compose.ProjectSourcePath(st.ZFSDataset)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			if err := copyProjectAssets(staging, filepath.Dir(projectPath)); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		if secondary == st.BackupNodeID {
			err = s.store.UpdateStackCompose(r.Context(), st.ID, canonical)
		} else {
			err = s.store.UpdateStackComposeAndSecondary(r.Context(), st.ID, canonical, secondary)
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		st.ComposeYAML = canonical
	}

	entry := run.StackStateChanged{
		StackID:           id,
		From:              inst.State,
		ExpectedUpdatedAt: inst.UpdatedAt,
		To:                updated.State,
		Event:             startEvent,
		Timestamp:         time.Now().UTC(),
		NodeID:            st.PrimaryNodeID,
	}
	if err := s.raft.Apply(entry, 10*time.Second); err != nil {
		writeError(w, http.StatusInternalServerError, "raft apply failed: "+err.Error())
		return
	}

	response := map[string]string{"state": string(updated.State)}
	if len(warnings) > 0 {
		response["image_warnings"] = strings.Join(warnings, "\n")
	}
	writeJSON(w, http.StatusAccepted, response)
}

func (s *Server) preflightSavedCompose(ctx context.Context, stack *config.Stack) error {
	spec, err := compose.ParseLifecycle(stack.ComposeYAML, stack.Name)
	if err != nil {
		return err
	}
	if err := spec.ValidateDeployment(); err != nil {
		return err
	}
	address := ""
	if spec.HasPorts {
		service, ok, err := ipam.StackService(ctx, s.db, stack.ID)
		if err != nil {
			return err
		}
		// Docker Compose validation needs a syntactically valid bind address.
		// Starting reserves and binds the real address if there isn't one yet.
		address = "192.0.2.1"
		if ok {
			address, _, _ = strings.Cut(service.Address, "/")
		}
	}
	runtime, err := compose.RuntimeYAML(stack.ComposeYAML, stack.Name, address)
	if err != nil {
		return err
	}
	_, err = s.hosts.Execute(ctx, stack.PrimaryNodeID, "compose.validate", ipc.ComposeUpPayload{StackID: stack.ID, DatasetPath: stack.ZFSDataset, ComposeFile: runtime})
	return err
}

func (s *Server) handleCreateAndStartStack(w http.ResponseWriter, r *http.Request, requestedName, requestedNode string) {
	name, err := compose.Slug(requestedName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.peerWorkloads != nil {
		s.moveNames.Lock()
		defer s.moveNames.Unlock()
		rows, err := s.db.Query(r.Context(), rqlite.Statement{SQL: `SELECT 1 FROM workload_move_reservations WHERE name=?`, Params: []any{name}})
		if err != nil {
			writeError(w, 503, err.Error())
			return
		}
		if len(rows.Values) != 0 {
			writeError(w, 409, "stack name is reserved by a move")
			return
		}
	}
	var source string
	var staging string
	contentType := strings.Split(r.Header.Get("Content-Type"), ";")[0]
	if contentType == "application/x-tar" {
		if err := os.MkdirAll("/floatlab", 0755); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		staging, err = os.MkdirTemp("/floatlab", ".staging-"+name+"-")
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		defer os.RemoveAll(staging)
		if err := compose.ExtractProject(r.Body, staging); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		data, err := os.ReadFile(filepath.Join(staging, "docker-compose.yml"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "archive must contain docker-compose.yml")
			return
		}
		source = string(data)
	} else {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		source = string(data)
	}
	if source == "" {
		writeError(w, http.StatusBadRequest, "compose project is required for a new stack")
		return
	}
	source, err = compose.CanonicalSource(source, name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	workingDir := filepath.Join("/floatlab", name)
	if staging != "" {
		workingDir = staging
	}
	spec, err := compose.ParseLifecycleAt(source, name, workingDir)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	nodes, err := s.store.ListNodes(r.Context())
	if err != nil || len(nodes) == 0 {
		writeError(w, http.StatusServiceUnavailable, "no execution node is registered")
		return
	}
	executionNode := requestedNode
	if s.cfg != nil && s.cfg.LocalNodeID != "" {
		if requestedNode != "" && requestedNode != s.cfg.LocalNodeID {
			writeError(w, http.StatusServiceUnavailable, "selected execution node is unavailable")
			return
		}
		executionNode = s.cfg.LocalNodeID
	}
	if executionNode == "" {
		executionNode = nodes[0].ID
	}
	if !slices.ContainsFunc(nodes, func(node *config.Node) bool { return node.ID == executionNode }) {
		writeError(w, http.StatusServiceUnavailable, "execution node is not registered")
		return
	}
	primary, secondary, err := s.composePlacement(r.Context(), spec.Extension)
	if err != nil {
		writeComposeValidationError(w, err)
		return
	}
	if primary != "" && primary != executionNode {
		writeErrorCode(w, 409, "workload_owner_mismatch", "create this stack through its owner node")
		return
	}
	dataset := compose.DatasetPath("floatlab", name)
	mode, delay := spec.Extension.Failover.Mode, spec.Extension.Failover.AutoTriggerAfter
	if mode == "" {
		mode = "manual"
	}
	if delay == "" && primary != "" {
		delay = "120s"
	}
	source, warnings := s.pinStackImages(r.Context(), executionNode, source, spec)
	if staging != "" {
		if _, err := s.hosts.Execute(r.Context(), executionNode, "fs.dataset.create", ipc.DatasetCreatePayload{Dataset: dataset, BlockSize: "32K", Compression: "lz4"}); err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		if err := copyProjectAssets(staging, filepath.Join("/floatlab", name)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	stack := &config.Stack{ID: uuid.NewString(), Name: name, PrimaryNodeID: executionNode, BackupNodeID: secondary, ComposeYAML: source, ZFSDataset: dataset, FailoverMode: mode, AutoTriggerAfter: delay}
	if err := s.reservePrivate(r.Context(), stack.ID); err != nil {
		writeError(w, 503, err.Error())
		return
	}
	if err := s.store.CreateStack(r.Context(), stack); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err := s.db.Execute(r.Context(), []rqlite.Statement{{SQL: `UPDATE operations SET stack_id=? WHERE id=?`, Params: []interface{}{stack.ID, operationID(r.Context())}}}); err != nil {
		writeError(w, http.StatusInternalServerError, "link install operation: "+err.Error())
		return
	}
	if err := s.raft.Apply(run.StackStateChanged{StackID: stack.ID, From: run.StateIdle, To: run.StateAdding, Event: run.EventAddStack, Timestamp: time.Now().UTC(), NodeID: stack.PrimaryNodeID}, 10*time.Second); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	response := map[string]string{"operation_id": operationID(r.Context()), "stack_id": stack.ID, "status": "pending"}
	if len(warnings) > 0 {
		response["image_warnings"] = strings.Join(warnings, "\n")
	}
	writeJSON(w, http.StatusAccepted, response)
}

func copyProjectAssets(staging, destination string) error {
	// The source file is published by hostd, under the project write lock.
	if err := os.Remove(filepath.Join(staging, "docker-compose.yml")); err != nil {
		return err
	}
	return compose.CopyProject(staging, destination)
}

func (s *Server) handleStopStack(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	st, err := s.store.CatalogStack(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	inst, ok := s.raft.FSM().State(id)
	if !ok {
		writeError(w, http.StatusConflict, "stack has no FSM state")
		return
	}

	updated, err := s.sm.Apply(r.Context(), inst, run.EventStopStack)
	if err != nil {
		if errors.Is(err, run.ErrInvalidTransition) || errors.Is(err, run.ErrTransitionInProgress) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	nodeID := st.PrimaryNodeID
	if inst.State == run.StateRunningBackup {
		nodeID = st.BackupNodeID
		if nodeID == "" {
			writeError(w, http.StatusConflict, "backup host required to stop stack")
			return
		}
	} else if (inst.State == run.StateFailed || inst.State == run.StateFailing || inst.State == run.StateExited || run.IsStopped(inst.State)) && inst.NodeID != "" {
		nodeID = inst.NodeID
	}

	entry := run.StackStateChanged{
		StackID:           id,
		From:              inst.State,
		ExpectedUpdatedAt: inst.UpdatedAt,
		To:                updated.State,
		Event:             run.EventStopStack,
		Timestamp:         time.Now().UTC(),
		NodeID:            nodeID,
	}
	if err := s.raft.Apply(entry, 10*time.Second); err != nil {
		writeError(w, http.StatusInternalServerError, "raft apply failed: "+err.Error())
		return
	}

	if updated.State == run.StateStopped {
		if err := s.ops.Update(r.Context(), operationID(r.Context()), "succeeded", "succeeded", ""); err != nil {
			writeError(w, http.StatusInternalServerError, "complete stop: "+err.Error())
			return
		}
	}

	writeJSON(w, http.StatusAccepted, map[string]string{"state": string(updated.State)})
}

func (s *Server) handleDeleteStack(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	stack, err := s.store.CatalogStack(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	purge := false
	if value := r.URL.Query().Get("purge"); value != "" {
		purge, err = strconv.ParseBool(value)
		if err != nil {
			writeError(w, http.StatusBadRequest, "purge must be a boolean")
			return
		}
	}
	nodeID := stackNode(stack, s.raft.FSM().State)
	if instance, ok := s.raft.FSM().State(id); ok {
		if !worker.StackRemovalAllowed(instance.State, purge) {
			writeError(w, http.StatusConflict, "stack cannot be terminated or purged in state "+string(instance.State))
			return
		}
		if instance.NodeID != "" && instance.State != run.StateRunningBackup {
			nodeID = instance.NodeID
		}
	}
	opID := operationID(r.Context())
	payload := worker.StackDeletePayload{OperationID: opID, StackID: id, NodeID: nodeID, PrimaryNodeID: stack.PrimaryNodeID, DatasetPath: stack.ZFSDataset, Purge: purge, Actor: actor(r)}
	if err := worker.EnqueueTask(r.Context(), s.db, "delete-"+opID, worker.TaskStackDelete, id, payload); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"operation_id": opID, "stack_id": id, "status": "pending"})
}

func (s *Server) handleGetStackState(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	inst, ok := s.raft.FSM().State(id)
	if !ok {
		writeError(w, http.StatusNotFound, "no FSM state for stack "+id)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		*run.StackInstance
		State run.State `json:"state"`
	}{StackInstance: inst, State: inst.State})
}

func (s *Server) handleGetStackContainers(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	st, err := s.store.GetStack(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}

	nodeID := stackNode(st, s.raft.FSM().State)

	raw, err := s.hosts.Execute(r.Context(), nodeID, "docker.list", ipc.DockerListPayload{StackID: id})
	if err != nil {
		writeError(w, http.StatusBadGateway, "hostd error: "+err.Error())
		return
	}
	var result ipc.DockerListResult
	if err := json.Unmarshal(raw, &result); err != nil {
		writeError(w, http.StatusInternalServerError, "parse hostd response: "+err.Error())
		return
	}
	containers := containerResponses(result.Containers, id, nodeID)
	writeJSON(w, http.StatusOK, containers)
}

func stackNode(st *config.Stack, state func(string) (*run.StackInstance, bool)) string {
	if inst, ok := state(st.ID); ok {
		if inst.State == run.StateRunningBackup && st.BackupNodeID != "" {
			return st.BackupNodeID
		}
		if (inst.State == run.StateExited || inst.State == run.StateFailing) && inst.NodeID != "" {
			return inst.NodeID
		}
	}
	return st.PrimaryNodeID
}

func containerResponses(containers []ipc.ContainerInfo, stackID, nodeID string) []containerResponse {
	result := make([]containerResponse, 0, len(containers))
	for _, c := range containers {
		result = append(result, containerResponse{ID: c.ID, Name: c.Name, Image: c.Image, Status: containerStatus(c.State), Health: c.Health, NodeID: nodeID, StackID: stackID, Service: c.Service})
	}
	return result
}

func containerStatus(state string) string {
	switch state {
	case "running", "paused", "starting", "error":
		return state
	case "restarting":
		return "starting"
	case "created", "exited", "dead", "removing":
		return "stopped"
	default:
		return "error"
	}
}

func (s *Server) handleStartStackContainer(w http.ResponseWriter, r *http.Request) {
	s.handleStackContainerLifecycle(w, r, "docker.start")
}

func (s *Server) handleStopStackContainer(w http.ResponseWriter, r *http.Request) {
	s.handleStackContainerLifecycle(w, r, "docker.stop")
}

func (s *Server) handleStackContainerLifecycle(w http.ResponseWriter, r *http.Request, action string) {
	id := chi.URLParam(r, "id")
	st, err := s.store.GetStack(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	inst, ok := s.raft.FSM().State(id)
	if !ok || (inst.State != run.StateRunningPrimary && inst.State != run.StateRunningBackup) {
		writeError(w, http.StatusConflict, "stack is not running")
		return
	}
	nodeID := stackNode(st, s.raft.FSM().State)
	containerID := chi.URLParam(r, "containerId")
	raw, err := s.hosts.Execute(r.Context(), nodeID, "docker.list", ipc.DockerListPayload{StackID: id})
	if err != nil {
		writeError(w, http.StatusBadGateway, "hostd error: "+err.Error())
		return
	}
	var listed ipc.DockerListResult
	if err := json.Unmarshal(raw, &listed); err != nil {
		writeError(w, http.StatusInternalServerError, "parse hostd response: "+err.Error())
		return
	}
	var container *ipc.ContainerInfo
	for i := range listed.Containers {
		candidate := &listed.Containers[i]
		if candidate.ID == containerID || candidate.Name == containerID {
			container = candidate
			break
		}
	}
	if container == nil {
		writeError(w, http.StatusNotFound, "container does not belong to stack")
		return
	}
	raw, err = s.hosts.Execute(r.Context(), nodeID, action, ipc.DockerContainerPayload{StackID: id, ContainerID: container.ID})
	if err != nil {
		writeError(w, http.StatusBadGateway, "hostd error: "+err.Error())
		return
	}
	var result ipc.DockerContainerResult
	if err := json.Unmarshal(raw, &result); err != nil {
		writeError(w, http.StatusInternalServerError, "parse hostd response: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, containerResponses([]ipc.ContainerInfo{result.Container}, id, nodeID)[0])
}
