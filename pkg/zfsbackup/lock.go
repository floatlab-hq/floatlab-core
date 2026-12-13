package zfsbackup

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

func LockDataset(ctx context.Context, dataset string) (func(), error) {
	return lockFile(ctx, dataset, syscall.LOCK_EX)
}

// Hold shared locks on ancestors, then an exclusive lock at the root of
// the operation. A parent transfer excludes child mutations, while siblings
// still proceed independently. Hostd keeps its exact dataset locks.
func lockTree(ctx context.Context, root string) (func(), error) {
	var release []func()
	unlock := func() {
		for i := len(release) - 1; i >= 0; i-- {
			release[i]()
		}
	}
	for i := range root + "/" {
		if i < len(root) && root[i] != '/' {
			continue
		}
		mode := syscall.LOCK_SH
		if i == len(root) {
			mode = syscall.LOCK_EX
		}
		done, err := lockFile(ctx, root[:i], mode)
		if err != nil {
			unlock()
			return nil, err
		}
		release = append(release, done)
	}
	return unlock, nil
}

func lockFile(ctx context.Context, dataset string, mode int) (func(), error) {
	if err := os.MkdirAll("/run/floatlab/backup-locks", 0700); err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(dataset)))
	file, err := os.OpenFile("/run/floatlab/backup-locks/"+key, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err := acquireFileLock(ctx, file, mode); err != nil {
		file.Close()
		return nil, err
	}
	return func() { _ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN); _ = file.Close() }, nil
}

func AcquireFileLock(ctx context.Context, file *os.File) error {
	return acquireFileLock(ctx, file, syscall.LOCK_EX)
}
func acquireFileLock(ctx context.Context, file *os.File, mode int) error {
	if ctx.Done() == nil {
		return syscall.Flock(int(file.Fd()), mode)
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		err := syscall.Flock(int(file.Fd()), mode|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return ctx.Err()
}
