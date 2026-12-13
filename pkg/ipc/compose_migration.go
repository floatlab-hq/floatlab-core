package ipc

// ComposeMigrationPayload uses a distinct command so older hosts cannot silently
// ignore the revision check and overwrite an unbacked project.
type ComposeMigrationPayload struct {
	ComposeSourcePayload
	OriginalSHA256 string `json:"original_sha256"`
}

type ComposeMigrationResult struct {
	BackupPath string `json:"backup_path"`
}
