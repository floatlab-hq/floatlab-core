package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestNotificationKeyPersistsAndRejectsUnsafeReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notification.key")
	first, err := loadNotificationKey(path)
	if err != nil || len(first) != 32 {
		t.Fatalf("initialize key: %v", err)
	}
	second, err := loadNotificationKey(path)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatalf("key changed on restart: %v", err)
	}
	if err = os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = loadNotificationKey(path); err == nil {
		t.Fatal("accepted public notification key")
	}
}
