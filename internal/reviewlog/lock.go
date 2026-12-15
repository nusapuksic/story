package reviewlog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/nusapuksic/story/internal/pathpolicy"
)

const ProjectLockPath = ".story/locks/mutation.lock"

var ErrProjectBusy = errors.New("project mutation lock busy")

// LockProject serializes project mutations across processes. The persistent
// lock file is held by the OS and automatically released if the process dies.
func LockProject(projectDir string) (func() error, error) {
	return LockProjectContext(context.Background(), projectDir)
}

// LockProjectContext allows the caller to cancel while waiting for admission.
func LockProjectContext(ctx context.Context, projectDir string) (func() error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := pathpolicy.Resolve(projectDir, ProjectLockPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	retry := time.NewTicker(100 * time.Millisecond)
	defer retry.Stop()
	for {
		if err := ctx.Err(); err != nil {
			f.Close()
			return nil, err
		}
		if err := tryLockFile(f); err == nil {
			return func() error {
				unlockErr := unlockFile(f)
				closeErr := f.Close()
				if unlockErr != nil {
					return unlockErr
				}
				return closeErr
			}, nil
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-deadline.C:
			f.Close()
			return nil, fmt.Errorf("%w: %s", ErrProjectBusy, path)
		case <-retry.C:
		}
	}
}
