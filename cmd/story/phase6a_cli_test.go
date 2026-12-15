package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/recovery"
	"github.com/nusapuksic/story/internal/store"
	"github.com/nusapuksic/story/internal/workspace"
)

func TestPhase6AReadOnlyCLIAndExplicitRepair(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "project")
	phase5CRequireCLI(t, dir, "init", dir, "--title", "Shared workspace")
	source := filepath.Join(t.TempDir(), "draft.md")
	phase5CWrite(t, source, "# Arrival\n\nMara arrives.\n")
	phase5CRequireCLI(t, dir, "import", "md", source, "--single-chapter")
	service, err := workspace.New(dir, workspace.Options{})
	if err != nil {
		t.Fatal(err)
	}
	want, err := service.Status()
	if err != nil {
		t.Fatal(err)
	}
	before := phase6AFiles(t, dir)
	var got workspace.Status
	if err := json.Unmarshal(phase5CRequireCLI(t, dir, "status"), &got); err != nil || got != want {
		t.Fatalf("CLI/service status parity: %+v %+v %v", got, want, err)
	}
	for _, args := range [][]string{{"doctor"}, {"project", "inspect"}, {"inspect", "chapter", "ch-0001"}, {"context", "Mara"}, {"compile", "--plan", "--goal", "scene-analysis"}, {"analysis", "list"}, {"review", "list"}} {
		phase5CRequireCLI(t, dir, args...)
	}
	if after := phase6AFiles(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatal("inspection changed project files")
	}
	if err := os.Remove(filepath.Join(dir, ".story", "index.sqlite")); err != nil {
		t.Fatal(err)
	}
	before = phase6AFiles(t, dir)
	for _, args := range [][]string{{"status"}, {"doctor"}, {"compile", "status"}, {"inspect", "chapter", "ch-0001"}, {"review", "list"}} {
		if _, err := phase4CLI(t, dir, args...); !errors.Is(err, store.ErrProjectionMissing) {
			t.Fatalf("%v should report missing projection: %v", args, err)
		}
	}
	var inspection workspace.Inspection
	if err := json.Unmarshal(phase5CRequireCLI(t, dir, "project", "inspect"), &inspection); err != nil || !inspection.ProjectionMissing {
		t.Fatalf("missing projection inspection: %+v %v", inspection, err)
	}
	// Durable evidence remains available without the disposable projection.
	phase5CRequireCLI(t, dir, "context", "Mara")
	if after := phase6AFiles(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatal("missing-projection inspection repaired files implicitly")
	}
	phase5CRequireCLI(t, dir, "index", "rebuild")
	phase5CRequireCLI(t, dir, "doctor")
	var upgrade workspace.UpgradeResult
	if err := json.Unmarshal(phase5CRequireCLI(t, dir, "project", "upgrade"), &upgrade); err != nil || upgrade.SchemaVersion != manuscriptrepo.CurrentSchemaVersion {
		t.Fatalf("explicit upgrade: %+v %v", upgrade, err)
	}
	status, err := service.Status()
	if err != nil || status.Title != want.Title || status.ProjectID != want.ProjectID || status.Chapters != want.Chapters || status.Paragraphs != want.Paragraphs {
		t.Fatalf("repair changed project identity/counts: %+v %v", status, err)
	}
	exported := filepath.Join(t.TempDir(), "export")
	phase5CRequireCLI(t, dir, "export", "create", exported)
	// Portable verification takes an artifact, with no bound project required.
	phase5CRequireCLI(t, source, "export", "verify", exported)
}

func TestPhase6ARecoveryInspectionAndUninitializedRoot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "project")
	before := phase6AFiles(t, filepath.Dir(dir))
	var inspection workspace.Inspection
	if err := json.Unmarshal(phase5CRequireCLI(t, dir, "project", "inspect"), &inspection); err != nil || inspection.Initialized {
		t.Fatalf("absent project inspection: %+v %v", inspection, err)
	}
	if !reflect.DeepEqual(before, phase6AFiles(t, filepath.Dir(dir))) {
		t.Fatal("inspection initialized an absent project")
	}
	phase5CRequireCLI(t, dir, "init", dir)
	journal := recovery.Journal{Kind: "import-replacement", RunID: "run-6a", State: recovery.StatePrepared, StageDir: "source/import-records/run-6a/staging", BackupDir: "source/import-records/run-6a/backup"}
	if err := recovery.Write(dir, journal); err != nil {
		t.Fatal(err)
	}
	before = phase6AFiles(t, dir)
	if err := json.Unmarshal(phase5CRequireCLI(t, dir, "project", "inspect"), &inspection); err != nil || !inspection.RecoveryRequired {
		t.Fatalf("pending recovery inspection: %+v %v", inspection, err)
	}
	if !reflect.DeepEqual(before, phase6AFiles(t, dir)) {
		t.Fatal("inspection recovered a journal implicitly")
	}
	if _, err := phase4CLI(t, dir, "status"); !errors.Is(err, recovery.ErrRecoveryRequired) {
		t.Fatalf("normal opening ignored recovery: %v", err)
	}
	phase5CRequireCLI(t, dir, "recover")
	if err := recovery.Check(dir); err != nil {
		t.Fatalf("explicit recovery: %v", err)
	}
}

func phase6AFiles(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	files := map[string][32]byte{}
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[rel] = sha256.Sum256(data)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return files
}
