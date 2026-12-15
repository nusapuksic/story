package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nusapuksic/story/internal/recovery"
	"github.com/nusapuksic/story/internal/reviewlog"
)

// LockForProvisioning holds the normal mutation lock before a project can be
// opened. Only the exact lock file and its ancestors are treated as empty.
func LockForProvisioning(dir string, requireEmpty bool) (func() error, error) {
	check := func() error {
		if err := ValidatePaths(dir); err != nil {
			return err
		}
		if requireEmpty {
			return requireEmptyProject(dir)
		}
		return recovery.Check(dir)
	}
	if err := check(); err != nil {
		return nil, err
	}
	unlock, err := reviewlog.LockProject(dir)
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		_ = unlock()
		return nil, err
	}
	return unlock, nil
}

func requireEmptyProject(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || len(entries) == 0 {
		return err
	}
	lockParts := strings.Split(reviewlog.ProjectLockPath, "/")
	current := dir
	for i, part := range lockParts {
		if len(entries) != 1 || entries[0].Name() != part {
			return fmt.Errorf("destination %s: %w", dir, ErrNotEmpty)
		}
		if i == len(lockParts)-1 {
			if entries[0].Type().IsRegular() {
				return nil
			}
			return fmt.Errorf("destination %s: %w", dir, ErrNotEmpty)
		}
		if !entries[0].IsDir() {
			return fmt.Errorf("destination %s: %w", dir, ErrNotEmpty)
		}
		current = filepath.Join(current, part)
		entries, err = os.ReadDir(current)
		if err != nil {
			return err
		}
		// A contender may have created only the lock's parent directories yet.
		if len(entries) == 0 {
			return nil
		}
	}
	return nil
}
