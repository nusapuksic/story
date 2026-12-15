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
	"strings"

	"github.com/nusapuksic/story/internal/pathpolicy"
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
	if err := validateJournal(projectDir, journal); err != nil {
		return fmt.Errorf("write recovery journal: %w", err)
	}
	if !validKind(journal.Kind) || !validState(journal.State) {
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
		if err := preflightRollback(projectDir, journal); err != nil {
			return err
		}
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
	for _, rel := range []string{"manuscript", "story.sqlite", "story.toml", ".story/index.sqlite"} {
		resolved, err := pathpolicy.Resolve(projectDir, rel)
		if err != nil {
			return err
		}
		if err := pathpolicy.CheckTree(resolved); err != nil {
			return err
		}
	}
	journals, err := journals(projectDir)
	if err != nil {
		return err
	}
	for _, journal := range journals {
		if err := preflightRollback(projectDir, journal); err != nil {
			return err
		}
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
	dir, err := pathpolicy.Resolve(projectDir, "source/import-records")
	if err != nil {
		return nil, err
	}
	if err := pathpolicy.CheckTree(dir); err != nil {
		return nil, err
	}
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
		if journal.RunID != entry.Name() || journal.Version != 1 || !validKind(journal.Kind) || !validState(journal.State) {
			return nil, fmt.Errorf("read recovery journal %s: invalid journal", entry.Name())
		}
		if err := validateJournal(projectDir, journal); err != nil {
			return nil, fmt.Errorf("read recovery journal %s: %w", entry.Name(), err)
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
	for _, pair := range [][2]string{{filepath.Join(backup, "chapters"), chapters}, {filepath.Join(backup, "toc.toml"), toc}} {
		if _, err := os.Stat(pair[0]); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := os.RemoveAll(pair[1]); err != nil {
			return err
		}
		if err := restoreIfExists(pair[0], pair[1]); err != nil {
			return err
		}
	}
	return nil
}

func preflightRollback(root string, journal Journal) error {
	if journal.State == StatePrepared || journal.State == StateComplete || journal.State == StateRolledBack || journal.State == StateDatabaseCommitted {
		return nil
	}
	backup := filepath.Join(root, filepath.FromSlash(journal.BackupDir))
	required := []string{"chapters", "toc.toml"}
	if journal.Kind == "legacy-migration" {
		required = []string{"manuscript/chapters", "manuscript/toc.toml", "story.toml"}
	}
	for _, rel := range required {
		path, err := pathpolicy.Resolve(backup, rel)
		if err != nil {
			return err
		}
		info, err := os.Stat(path)
		// An installing replacement can have stopped before its first rename.
		// Missing backups in that state leave their original component intact.
		if errors.Is(err, os.ErrNotExist) && journal.Kind == "import-replacement" && journal.State == StateInstalling {
			continue
		}
		if err != nil {
			return fmt.Errorf("%w: required rollback backup %s: %v", ErrRecoveryRequired, rel, err)
		}
		if (filepath.Base(rel) == "chapters" && !info.IsDir()) || (filepath.Base(rel) != "chapters" && !info.Mode().IsRegular()) {
			return fmt.Errorf("%w: wrong rollback backup type for %s", ErrRecoveryRequired, rel)
		}
	}
	return nil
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
	normalized, err := pathpolicy.NormalizeRelative(value)
	return err == nil && normalized == value
}

func validateJournal(root string, journal Journal) error {
	run, err := pathpolicy.NormalizeRelative(journal.RunID)
	if err != nil || strings.Contains(run, "/") {
		return fmt.Errorf("%w: invalid recovery run ID", pathpolicy.ErrPathNotAllowed)
	}
	prefix := "source/import-records/" + run + "/"
	for _, rel := range []string{journal.StageDir, journal.BackupDir} {
		if !validRelative(rel) || !strings.HasPrefix(rel, prefix) {
			return fmt.Errorf("%w: recovery path must belong to its run", pathpolicy.ErrPathNotAllowed)
		}
		resolved, err := pathpolicy.Resolve(root, rel)
		if err != nil {
			return err
		}
		if err := pathpolicy.CheckTree(resolved); err != nil {
			return err
		}
	}
	_, err = pathpolicy.Resolve(root, "source/import-records/"+run+"/transaction.json")
	return err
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
