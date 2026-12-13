package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/run"
	"github.com/go-chi/chi/v5"
	"gopkg.in/yaml.v3"
)

type placementChange struct {
	Field    string `json:"field"`
	NodeID   string `json:"node_id"`
	NodeName string `json:"node_name"`
	Role     string `json:"role"`
}
type migrationPreview struct {
	StackID  string            `json:"stack_id"`
	NodeID   string            `json:"node_id"`
	Required bool              `json:"required"`
	Revision string            `json:"revision,omitempty"`
	Changes  []placementChange `json:"changes"`
}

func (s *Server) handlePreviewComposeMigration(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	preview, _, ok := s.prepareMigration(w, r)
	if ok {
		writeJSON(w, http.StatusOK, preview)
	}
}

func (s *Server) handleApplyComposeMigration(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Revision string `json:"revision"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF || len(req.Revision) != 64 {
		writeError(w, http.StatusBadRequest, "provide the revision from the placement preview")
		return
	}
	if _, err := hex.DecodeString(req.Revision); err != nil {
		writeError(w, http.StatusBadRequest, "invalid revision")
		return
	}
	preview, payload, ok := s.prepareMigration(w, r)
	if !ok {
		return
	}
	if !preview.Required || preview.Revision != req.Revision {
		writeErrorCode(w, http.StatusConflict, "compose_changed", "Compose or placement changed. Preview again.")
		return
	}
	instance, found := s.raft.FSM().State(preview.StackID)
	if !found || (!run.IsStopped(instance.State) && instance.State != run.StateRunningPrimary && instance.State != run.StateFailed) {
		writeError(w, http.StatusConflict, "wait for a stable primary before converting placement")
		return
	}
	raw, err := s.hosts.Execute(r.Context(), preview.NodeID, "compose.source.migrate", payload)
	if err != nil {
		writeError(w, http.StatusConflict, "host could not validate, back up or replace Compose. Check the project and preview again.")
		return
	}
	var result ipc.ComposeMigrationResult
	if json.Unmarshal(raw, &result) != nil || result.BackupPath == "" {
		writeError(w, http.StatusServiceUnavailable, "host did not confirm the migration. Reload the project.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) prepareMigration(w http.ResponseWriter, r *http.Request) (migrationPreview, ipc.ComposeMigrationPayload, bool) {
	var preview migrationPreview
	var payload ipc.ComposeMigrationPayload
	ctx := r.Context()
	stack, err := s.store.CatalogStack(ctx, chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "stack unavailable")
		return preview, payload, false
	}
	if !stack.ComposeFile || stack.PrimaryNodeID != s.cfg.LocalNodeID {
		writeError(w, http.StatusConflict, "open the published project on its primary host")
		return preview, payload, false
	}
	source, err := s.store.ReadStackCompose(ctx, stack.ID)
	if err != nil {
		writeError(w, http.StatusConflict, "cannot read the project's Compose file")
		return preview, payload, false
	}
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "cannot read assigned hosts")
		return preview, payload, false
	}
	candidate, changes, err := convertPlacement(source, stack, nodes)
	if err != nil {
		writeErrorCode(w, http.StatusConflict, "compose_placement_blocked", fmt.Sprintf("%s on %s: %s", stack.Name, stack.PrimaryNodeID, err))
		return preview, payload, false
	}
	preview = migrationPreview{StackID: stack.ID, NodeID: stack.PrimaryNodeID, Required: len(changes) > 0, Changes: changes}
	if preview.Required {
		payload = ipc.ComposeMigrationPayload{ComposeSourcePayload: ipc.ComposeSourcePayload{StackID: stack.ID, DatasetPath: stack.ZFSDataset, ComposeFile: candidate}, OriginalSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(source)))}
		bound, _ := json.Marshal([]any{payload, preview})
		preview.Revision = fmt.Sprintf("%x", sha256.Sum256(bound))
	}
	return preview, payload, true
}

// Edit only the legacy mapping. Keep comments, aliases and literal service
// commands in the document instead of round-tripping a rendered Docker model.
func convertPlacement(source string, stack *config.Stack, nodes []*config.Node) (string, []placementChange, error) {
	var doc yaml.Node
	d := yaml.NewDecoder(strings.NewReader(source))
	if d.Decode(&doc) != nil || d.Decode(new(yaml.Node)) != io.EOF || doc.Content[0].Kind != yaml.MappingNode {
		return "", nil, errors.New("expected a single Compose document")
	}
	var project map[string]any
	if doc.Decode(&project) != nil {
		return "", nil, errors.New("check duplicate or invalid Compose fields")
	}
	changes := []placementChange{}
	root := doc.Content[0].Content
	var ext *yaml.Node
	for i := 0; i < len(root); i += 2 {
		if root[i].Value == "x-fl-stack" {
			ext = root[i+1]
		}
	}
	if ext == nil || ext.Kind != yaml.MappingNode || ext.Anchor != "" {
		return "", nil, errors.New("provide a direct x-fl-stack mapping")
	}
	var kept []*yaml.Node
	placement := map[string]map[string]string{}
	version, modern := false, false
	for i := 0; i < len(ext.Content); i += 2 {
		key, value := ext.Content[i], ext.Content[i+1]
		switch key.Value {
		case "schema_version":
			if value.Tag != "!!int" || value.Value != "1" || value.Anchor != "" {
				return "", nil, errors.New("unsupported x-fl-stack.schema_version")
			}
			version = true
		case "primary_node", "secondary_node":
			role := strings.TrimSuffix(key.Value, "_node")
			expected := stack.PrimaryNodeID
			if role == "secondary" {
				expected = stack.BackupNodeID
			}
			if value.Tag != "!!str" || value.Anchor != "" || value.Value == "" {
				return "", nil, fmt.Errorf("check x-fl-stack.%s", key.Value)
			}
			node, err := resolvePlacementNode(nodes, value.Value, expected)
			if err != nil {
				return "", nil, fmt.Errorf("x-fl-stack.%s: %w", key.Value, err)
			}
			placement[node.Name] = map[string]string{"type": role}
			changes = append(changes, placementChange{Field: "x-fl-stack." + key.Value, NodeID: node.ID, NodeName: node.Name, Role: role})
		default:
			if key.Value == "nodes" {
				modern = true
			}
			kept = append(kept, key, value)
		}
	}
	if len(changes) == 0 && !version {
		if _, _, err := compose.ReadStackExtension(source); err != nil {
			return "", nil, errors.New("repair invalid x-fl-stack fields")
		}
		return source, changes, nil
	}
	if modern || len(changes) == 0 || len(placement) != len(changes) || (stack.BackupNodeID != "" && len(changes) != 2) {
		return "", nil, errors.New("check x-fl-stack.primary_node and secondary_node against the assigned hosts and remove mixed placement formats")
	}
	var mapping yaml.Node
	if err := mapping.Encode(placement); err != nil {
		return "", nil, err
	}
	ext.Content = append(kept, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "nodes"}, &mapping)
	raw, err := yaml.Marshal(&doc)
	if err != nil {
		return "", nil, err
	}
	candidate := string(raw)
	_, spec, err := validateComposeDeployment(candidate, stack.Name)
	if err != nil || spec.Extension.NodeName("primary") == "" {
		return "", nil, errors.New("converted Compose is invalid. Check x-fl-stack and service settings before migrating")
	}
	for _, change := range changes {
		if spec.Extension.NodeName(change.Role) != change.NodeName {
			return "", nil, fmt.Errorf("%s: converted name does not match the assigned host", change.Field)
		}
	}
	return candidate, changes, nil
}

func resolvePlacementNode(nodes []*config.Node, ref, expected string) (*config.Node, error) {
	var resolved *config.Node
	for _, node := range nodes {
		if node.ID == ref || node.Name == ref {
			if resolved != nil {
				return nil, errors.New("ambiguous host reference")
			}
			resolved = node
		}
	}
	if resolved == nil || resolved.ID != expected || strings.TrimSpace(resolved.Name) == "" {
		return nil, errors.New("host must match the assigned node and have a name")
	}
	for _, node := range nodes {
		if node != resolved && node.Name == resolved.Name {
			return nil, errors.New("assign a unique host name before migration")
		}
	}
	return resolved, nil
}
