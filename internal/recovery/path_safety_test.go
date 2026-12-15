package recovery

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/pathpolicy"
)

func TestRecoveryRejectsEscapingJournalBeforeRemovingCanonicalFiles(t *testing.T) {
	parent := t.TempDir()
	root, outside := filepath.Join(parent, "project"), filepath.Join(parent, "outside")
	canonical := filepath.Join(root, "manuscript", "chapters", "keep.md")
	for _, name := range []string{canonical, filepath.Join(outside, "chapters", "secret.md")} {
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("unchanged"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	journal := Journal{Version: 1, Kind: "import-replacement", RunID: "import-escape", State: StateInstalling, StageDir: "source/import-records/import-escape/stage", BackupDir: "../outside"}
	data, err := json.Marshal(journal)
	if err != nil {
		t.Fatal(err)
	}
	journalPath := Path(root, journal.RunID)
	if err := os.MkdirAll(filepath.Dir(journalPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journalPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Recover(root); !errors.Is(err, pathpolicy.ErrPathNotAllowed) {
		t.Fatalf("escaping journal was not rejected: %v", err)
	}
	for _, name := range []string{canonical, filepath.Join(outside, "chapters", "secret.md")} {
		data, err := os.ReadFile(name)
		if err != nil || string(data) != "unchanged" {
			t.Fatalf("recovery changed %s: %q %v", name, data, err)
		}
	}
	journal.RunID = "../outside"
	if err := Write(root, journal); !errors.Is(err, pathpolicy.ErrPathNotAllowed) {
		t.Fatalf("escaping journal ID accepted: %v", err)
	}
}

func TestRecoveryMissingBackupNeverErasesOriginal(t *testing.T) {
	for _, state := range []string{StateInstalling, StateFilesInstalled} {
		t.Run(state, func(t *testing.T) {
			root := t.TempDir()
			canonical := filepath.Join(root, "manuscript", "chapters", "keep.md")
			if err := os.MkdirAll(filepath.Dir(canonical), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(canonical, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			journal := Journal{Version: 1, Kind: "import-replacement", RunID: "import-missing", State: state, StageDir: "source/import-records/import-missing/stage", BackupDir: "source/import-records/import-missing/backup"}
			if err := Write(root, journal); err != nil {
				t.Fatal(err)
			}
			err := Recover(root)
			if state == StateFilesInstalled && !errors.Is(err, ErrRecoveryRequired) {
				t.Fatalf("missing committed backup not reported: %v", err)
			}
			if state == StateInstalling && err != nil {
				t.Fatalf("pre-rename interruption cannot recover: %v", err)
			}
			data, err := os.ReadFile(canonical)
			if err != nil || string(data) != "original" {
				t.Fatalf("missing backup erased canonical file: %q %v", data, err)
			}
		})
	}
}
