package reviewlog

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/nusapuksic/story/internal/pathpolicy"
)

const ProjectLockPath = ".story/locks/mutation.lock"

// LockProject serializes project mutations across processes. The persistent
// lock file is held by the OS and automatically released if the process dies.
func LockProject(projectDir string) (func() error, error) {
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
	deadline := time.Now().Add(30 * time.Second)
	for {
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
		if time.Now().After(deadline) {
			f.Close()
			return nil, fmt.Errorf("project mutation lock busy: %s", path)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
