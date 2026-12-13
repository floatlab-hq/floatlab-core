package hostd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/floatlab/floatlab-core/internal/update"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/ipc"
)

func (d *Dispatcher) composeSourceMigrate(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ComposeMigrationPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	_, path, err := composeArgs(p.StackID, p.DatasetPath)
	if err != nil {
		return nil, err
	}
	if p.OriginalSHA256 == "" || p.ComposeFile == "" {
		return nil, fmt.Errorf("missing Compose migration revision or candidate")
	}
	if _, err := d.validateCompose(ctx, raw); err != nil {
		return nil, fmt.Errorf("validate Compose migration: %w", err)
	}
	return migrateComposeSource(ctx, path, p)
}

func migrateComposeSource(ctx context.Context, path string, p ipc.ComposeMigrationPayload) (ipc.ComposeMigrationResult, error) {
	var result ipc.ComposeMigrationResult
	// The same SQLite write transaction serializes this check with ordinary publications.
	err := publishComposeSourceChecked(ctx, path, p.StackID, []byte(p.ComposeFile), func(current []byte, stateDir string) error {
		digest := fmt.Sprintf("%x", sha256.Sum256(current))
		if len(current) == 0 || digest != p.OriginalSHA256 {
			return fmt.Errorf("Compose changed since preview")
		}
		result.BackupPath = filepath.Join(stateDir, "compose-before-placement-"+digest+".yml")
		if err := update.ReplaceFile(result.BackupPath, current, 0600); err != nil {
			return fmt.Errorf("back up Compose: %w", err)
		}
		// Detect external edits made while the backup was being synced.
		latest, err := compose.ReadProjectSource(path)
		if err != nil || latest != string(current) {
			return fmt.Errorf("Compose changed during backup")
		}
		return nil
	})
	return result, err
}
