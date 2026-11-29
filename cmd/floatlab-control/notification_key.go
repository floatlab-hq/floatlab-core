package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/floatlab/floatlab-core/internal/credentials"
)

// Notification credentials stay node-owned when enrollment replaces shared lab keys.
func loadNotificationKey(path string) ([]byte, error) {
	var key []byte
	err := credentials.ReadPrivate(path, &key)
	if errors.Is(err, os.ErrNotExist) {
		key, err = credentials.Random(32)
		if err == nil {
			err = credentials.WritePrivate(path, key)
		}
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("notification key must contain 32 bytes")
	}
	return key, nil
}
