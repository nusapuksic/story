package manuscriptrepo

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestExistingRepositoryReadsRequireExplicitUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "story # old.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations[:4] {
		if _, err := db.Exec(migration.up); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations VALUES (?, 'now')`, migration.version); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, openExisting := range []func(string) (*Repository, error){Open, OpenReadOnly} {
		if repo, err := openExisting(path); !errors.Is(err, ErrStorageUpgradeRequired) || repo != nil {
			t.Fatalf("old schema opened without explicit upgrade: repo=%v err=%v", repo, err)
		}
	}
	version, err := SchemaVersion(path)
	if err != nil || version != 4 {
		t.Fatalf("old schema inspection = %d, %v", version, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("opening old storage changed bytes: %v", err)
	}
	repo, err := Upgrade(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	version, err = SchemaVersion(path)
	if err != nil || version != CurrentSchemaVersion {
		t.Fatalf("explicit upgrade = %d, %v", version, err)
	}
	repo, err = OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
}

func TestReadOnlyRepositoryCannotPublishOrCreateStorage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "story # current.sqlite")
	if _, err := OpenReadOnly(path); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("missing storage: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read created missing database: %v", err)
	}
	repo, err := Initialize(path, ProjectMetadata{ProjectID: "project-readonly"})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	repo, err = OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if metadata, err := repo.Metadata(); err != nil || metadata.ProjectID != "project-readonly" {
		t.Fatalf("read metadata: %+v %v", metadata, err)
	}
	_, _, writeErr := repo.StartRun(StartRunInput{RequestSignature: "request", Goal: "scene-analysis", ScopeJSON: "{}", SourceSignature: "source", Tasks: []TaskDefinition{{Signature: "task", Instruction: "Analyze"}}})
	if writeErr == nil {
		t.Fatal("read-only repository allowed a durable mutation")
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("read-only access changed durable bytes: %v", err)
	}
}
