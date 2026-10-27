package recovery

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRecoverRestoresFilesBeforeDatabaseCommit(t *testing.T) {
	dir := t.TempDir()
	chapters := filepath.Join(dir, "manuscript", "chapters")
	if err := os.MkdirAll(chapters, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chapters, "new.md"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manuscript", "toc.toml"), []byte("new toc"), 0o644); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(dir, "source", "import-records", "import-1", "replacement-backup")
	if err := os.MkdirAll(filepath.Join(backup, "chapters"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, "chapters", "old.md"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, "toc.toml"), []byte("old toc"), 0o644); err != nil {
		t.Fatal(err)
	}
	journal := Journal{Version: 1, Kind: "import-replacement", RunID: "import-1", State: StateInstalling, StageDir: "source/import-records/import-1/replacement-stage/manuscript", BackupDir: "source/import-records/import-1/replacement-backup"}
	if err := Write(dir, journal); err != nil {
		t.Fatal(err)
	}
	if err := Check(dir); !errors.Is(err, ErrRecoveryRequired) {
		t.Fatalf("Check = %v, want recovery required", err)
	}
	if err := Recover(dir); err != nil {
		t.Fatal(err)
	}
	if err := Check(dir); err != nil {
		t.Fatalf("Check after recovery = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(chapters, "old.md")); err != nil || string(data) != "old" {
		t.Fatalf("restored chapter = %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "manuscript", "toc.toml")); err != nil || string(data) != "old toc" {
		t.Fatalf("restored toc = %q, %v", data, err)
	}
	if err := Recover(dir); err != nil {
		t.Fatalf("second recovery = %v", err)
	}
}

func TestCheckRejectsTraversalJournal(t *testing.T) {
	dir := t.TempDir()
	path := Path(dir, "import-1")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"kind":"import-replacement","run_id":"import-1","state":"prepared","stage_dir":"../outside","backup_dir":"source/import-records/import-1/backup"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Check(dir); err == nil {
		t.Fatal("traversal journal unexpectedly accepted")
	}
}

func TestRecoverPreparedDoesNotTouchLiveManuscript(t *testing.T) {
	dir := t.TempDir()
	chapter := filepath.Join(dir, "manuscript", "chapters", "live.md")
	if err := os.MkdirAll(filepath.Dir(chapter), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chapter, []byte("live"), 0o644); err != nil {
		t.Fatal(err)
	}
	journal := Journal{Version: 1, Kind: "import-replacement", RunID: "import-2", State: StatePrepared, StageDir: "source/import-records/import-2/replacement-stage/manuscript", BackupDir: "source/import-records/import-2/replacement-backup"}
	if err := Write(dir, journal); err != nil {
		t.Fatal(err)
	}
	if err := Recover(dir); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(chapter); err != nil || string(data) != "live" {
		t.Fatalf("live chapter changed by prepared recovery: %q, %v", data, err)
	}
}
