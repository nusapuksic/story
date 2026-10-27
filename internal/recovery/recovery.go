// Package recovery owns durable, explicit recovery records for mutations that
// cross the filesystem/database boundary. Records live outside .story because
// .story is disposable.
package recovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

var ErrRecoveryRequired = errors.New("project recovery required")

const (
	StatePrepared          = "prepared"
	StateInstalling        = "installing"
	StateFilesInstalled    = "files_installed"
	StateDatabaseCommitted = "database_committed"
	StateComplete          = "complete"
	StateRolledBack        = "rolled_back"
)

type Journal struct {
	Version    int    `json:"version"`
	Kind       string `json:"kind"`
	RunID      string `json:"run_id"`
	State      string `json:"state"`
	StageDir   string `json:"stage_dir"`
	BackupDir  string `json:"backup_dir"`
	TargetHash string `json:"target_hash"`
}

func Path(projectDir, runID string) string {
	return filepath.Join(projectDir, "source", "import-records", runID, "transaction.json")
}

func Write(projectDir string, journal Journal) error {
	if journal.Version == 0 {
		journal.Version = 1
	}
	if !validKind(journal.Kind) || journal.RunID == "" || !validState(journal.State) || !validRelative(journal.StageDir) || !validRelative(journal.BackupDir) {
		return errors.New("write recovery journal: invalid journal")
	}
	path := Path(projectDir, journal.RunID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("write recovery journal: %w", err)
	}
	data, err := json.MarshalIndent(journal, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".transaction.*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func Check(projectDir string) error {
	journals, err := journals(projectDir)
	if err != nil {
		return err
	}
	for _, journal := range journals {
		if journal.State != StateComplete && journal.State != StateRolledBack {
			return fmt.Errorf("%w: %s %s is %s; run story recover", ErrRecoveryRequired, journal.Kind, journal.RunID, journal.State)
		}
	}
	return nil
}

// Recover restores pre-replacement files before the database is committed.
// It is safe to repeat and never silently repairs a post-commit operation.
func Recover(projectDir string) error {
	journals, err := journals(projectDir)
	if err != nil {
		return err
	}
	for _, journal := range journals {
		if journal.State == StateComplete || journal.State == StateRolledBack {
			continue
		}
		if journal.State == StateDatabaseCommitted {
			// Durable state and canonical files agree. Discard only the
			// replaceable projection so the next reader rebuilds it from the
			// committed snapshot instead of serving a mixed old index.
			if err := os.Remove(filepath.Join(projectDir, ".story", "index.sqlite")); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			journal.State = StateComplete
			if err := Write(projectDir, journal); err != nil {
				return err
			}
			continue
		}
		if journal.State != StatePrepared {
			if err := rollbackFiles(projectDir, journal); err != nil {
				return err
			}
		}
		journal.State = StateRolledBack
		if err := Write(projectDir, journal); err != nil {
			return err
		}
	}
	return nil
}

func journals(projectDir string) ([]Journal, error) {
	dir := filepath.Join(projectDir, "source", "import-records")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []Journal
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name(), "transaction.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var journal Journal
		if err := json.Unmarshal(data, &journal); err != nil {
			return nil, fmt.Errorf("read recovery journal %s: %w", entry.Name(), err)
		}
		if journal.RunID != entry.Name() || journal.Version != 1 || !validKind(journal.Kind) || !validState(journal.State) || !validRelative(journal.StageDir) || !validRelative(journal.BackupDir) {
			return nil, fmt.Errorf("read recovery journal %s: invalid journal", entry.Name())
		}
		result = append(result, journal)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].RunID < result[j].RunID })
	return result, nil
}

func rollbackFiles(projectDir string, journal Journal) error {
	if journal.Kind == "legacy-migration" {
		return rollbackMigration(projectDir, journal)
	}
	chapters := filepath.Join(projectDir, "manuscript", "chapters")
	toc := filepath.Join(projectDir, "manuscript", "toc.toml")
	backup := filepath.Join(projectDir, filepath.FromSlash(journal.BackupDir))
	_ = os.RemoveAll(chapters)
	_ = os.Remove(toc)
	if err := restoreIfExists(filepath.Join(backup, "chapters"), chapters); err != nil {
		return err
	}
	return restoreIfExists(filepath.Join(backup, "toc.toml"), toc)
}

func rollbackMigration(projectDir string, journal Journal) error {
	backup := filepath.Join(projectDir, filepath.FromSlash(journal.BackupDir))
	manuscriptDir := filepath.Join(projectDir, "manuscript")
	_ = os.RemoveAll(filepath.Join(manuscriptDir, "chapters"))
	_ = os.Remove(filepath.Join(manuscriptDir, "toc.toml"))
	// A migration backup is a documented rollback artifact, not a one-shot
	// transaction scratch area. Copy it back so a crash recovery does not
	// consume the only verified pre-migration snapshot.
	if err := restoreCopyIfExists(filepath.Join(backup, "manuscript", "chapters"), filepath.Join(manuscriptDir, "chapters")); err != nil {
		return err
	}
	if err := restoreCopyIfExists(filepath.Join(backup, "manuscript", "toc.toml"), filepath.Join(manuscriptDir, "toc.toml")); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(projectDir, "story.sqlite")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := restoreCopyIfExists(filepath.Join(backup, "story.sqlite"), filepath.Join(projectDir, "story.sqlite")); err != nil {
		return err
	}
	return restoreCopyIfExists(filepath.Join(backup, "story.toml"), filepath.Join(projectDir, "story.toml"))
}

func restoreCopyIfExists(source, destination string) error {
	info, err := os.Stat(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, err := filepath.Rel(source, path)
			if err != nil {
				return err
			}
			target := filepath.Join(destination, rel)
			if entry.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			return copyFile(path, target)
		})
	}
	return copyFile(source, destination)
}

func copyFile(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func restoreIfExists(source, destination string) error {
	if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	return os.Rename(source, destination)
}
func validRelative(value string) bool {
	clean := filepath.Clean(value)
	return value != "" && !filepath.IsAbs(value) && filepath.ToSlash(clean) == value && clean != "." && clean != ".." && len(clean) > 2
}
func validState(value string) bool {
	switch value {
	case StatePrepared, StateInstalling, StateFilesInstalled, StateDatabaseCommitted, StateComplete, StateRolledBack:
		return true
	}
	return false
}

func validKind(value string) bool {
	return value == "import-replacement" || value == "legacy-migration"
}
