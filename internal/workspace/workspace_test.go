package workspace_test

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/nusapuksic/story/internal/importmd"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/recovery"
	"github.com/nusapuksic/story/internal/reviewlog"
	"github.com/nusapuksic/story/internal/store"
	"github.com/nusapuksic/story/internal/workspace"
)

func newService(t *testing.T, root string, options workspace.Options) *workspace.Service {
	t.Helper()
	service, err := workspace.New(root, options)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func populated(t *testing.T) (*workspace.Service, string) {
	t.Helper()
	directory := t.TempDir()
	root, source := filepath.Join(directory, "project"), filepath.Join(directory, "draft.md")
	if err := os.WriteFile(source, []byte("# Journey\n\nMara travels.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	service := newService(t, root, workspace.Options{SourceRoots: []string{source}})
	if _, err := service.Init(project.InitOptions{Title: "Shared workflow"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Import(source, importmd.Options{SingleChapter: true}, false); err != nil {
		t.Fatal(err)
	}
	return service, source
}

func snapshot(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	result := map[string][32]byte{}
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
		result[rel] = sha256.Sum256(data)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestWorkspaceReadsDoNotRepairProjectionOrUpgradeStorage(t *testing.T) {
	service, _ := populated(t)
	status, err := service.Status()
	if err != nil || status.Title != "Shared workflow" || status.Chapters != 1 || status.Paragraphs != 1 || status.LastImport == "" {
		t.Fatalf("shared status = %+v, %v", status, err)
	}
	before := snapshot(t, service.Root)
	if health, err := service.Health(); err != nil || health.Issues != 0 {
		t.Fatalf("health = %+v, %v", health, err)
	}
	if inspected, err := service.Inspect(); err != nil || !inspected.Initialized || inspected.ProjectID != status.ProjectID || inspected.ProjectionMissing {
		t.Fatalf("inspection = %+v, %v", inspected, err)
	}
	if !reflect.DeepEqual(before, snapshot(t, service.Root)) {
		t.Fatal("inspection changed project files")
	}
	if err := os.Remove(filepath.Join(service.Root, project.IndexPath)); err != nil {
		t.Fatal(err)
	}
	before = snapshot(t, service.Root)
	if _, err := service.Status(); !errors.Is(err, store.ErrProjectionMissing) {
		t.Fatalf("missing projection status = %v", err)
	}
	if inspected, err := service.Inspect(); err != nil || !inspected.ProjectionMissing {
		t.Fatalf("missing projection inspection = %+v, %v", inspected, err)
	}
	if _, err := service.Health(); !errors.Is(err, store.ErrProjectionMissing) {
		t.Fatalf("missing projection health = %v", err)
	}
	if !reflect.DeepEqual(before, snapshot(t, service.Root)) {
		t.Fatal("read silently rebuilt missing projection")
	}
	if err := service.RebuildIndex(); err != nil {
		t.Fatal(err)
	}
	// A storage version requiring an upgrade must remain unchanged even when
	// the caller asks for status/health. The real upgrade migration is covered
	// by manuscriptrepo's version fixtures; this checks application wiring.
	db, err := sql.Open("sqlite", filepath.Join(service.Root, project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM schema_migrations WHERE version = ?", manuscriptrepo.CurrentSchemaVersion); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before = snapshot(t, service.Root)
	if inspected, err := service.Inspect(); err != nil || !inspected.StorageUpgradeRequired {
		t.Fatalf("old storage inspection = %+v, %v", inspected, err)
	}
	if _, err := service.Health(); !errors.Is(err, manuscriptrepo.ErrStorageUpgradeRequired) {
		t.Fatalf("old storage health = %v", err)
	}
	if _, err := service.Status(); !errors.Is(err, manuscriptrepo.ErrStorageUpgradeRequired) {
		t.Fatalf("old storage status = %v", err)
	}
	if !reflect.DeepEqual(before, snapshot(t, service.Root)) {
		t.Fatal("read silently upgraded storage")
	}
}

func TestWorkspaceFixedGrantsAndPortableRoundTrip(t *testing.T) {
	dir := t.TempDir()
	root, source, artifacts := filepath.Join(dir, "project"), filepath.Join(dir, "draft.md"), filepath.Join(dir, "artifacts")
	if err := os.WriteFile(source, []byte("# Journey\n\nMara travels.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	denied := newService(t, root, workspace.Options{})
	if _, err := denied.Import(source, importmd.Options{SingleChapter: true}, true); !errors.Is(err, pathpolicy.ErrPathNotAllowed) {
		t.Fatalf("ungranted import = %v", err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("denied import initialized root: %v", err)
	}
	if err := os.Mkdir(artifacts, 0o700); err != nil {
		t.Fatal(err)
	}
	outputOnly := filepath.Join(artifacts, "output.md")
	if err := os.WriteFile(outputOnly, []byte("Only an output grant."), 0o600); err != nil {
		t.Fatal(err)
	}
	restricted := newService(t, root, workspace.Options{SourceRoots: []string{source}, OutputRoots: []string{artifacts}})
	if _, err := restricted.Import(outputOnly, importmd.Options{SingleChapter: true}, true); !errors.Is(err, pathpolicy.ErrPathNotAllowed) {
		t.Fatalf("output-only import = %v", err)
	}
	if _, err := restricted.Import(source, importmd.Options{TOC: outputOnly}, true); !errors.Is(err, pathpolicy.ErrPathNotAllowed) {
		t.Fatalf("output-only TOC = %v", err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("output-only grant initialized root: %v", err)
	}
	sourceGrants := []string{source}
	service := newService(t, root, workspace.Options{SourceRoots: sourceGrants, OutputRoots: []string{artifacts}})
	sourceGrants[0] = filepath.Join(dir, "other.md")
	if _, err := service.Import(source, importmd.Options{SingleChapter: true}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Export(filepath.Join(root, "nested-export")); !errors.Is(err, pathpolicy.ErrPathNotAllowed) {
		t.Fatalf("overlapping export = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "nested-export")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("overlap rejection created destination")
	}
	exported, backup := filepath.Join(artifacts, "export"), filepath.Join(artifacts, "backup")
	manifest, err := service.Export(exported)
	if err != nil || manifest.ProjectID == "" {
		t.Fatalf("export = %+v %v", manifest, err)
	}
	if _, err := service.Verify(exported); err != nil {
		t.Fatal(err)
	}
	if err := service.Backup(backup); err != nil {
		t.Fatal(err)
	}
	if _, err := denied.Verify(exported); !errors.Is(err, pathpolicy.ErrPathNotAllowed) {
		t.Fatalf("ungranted verify = %v", err)
	}
	restored := newService(t, filepath.Join(dir, "restored"), workspace.Options{SourceRoots: []string{exported}})
	p, err := restored.Restore(exported)
	if err != nil || p.Config.ProjectID != manifest.ProjectID {
		t.Fatalf("restore = %+v %v", p, err)
	}
	if _, err := restored.Upgrade(); err != nil {
		t.Fatal(err)
	}
	for _, copyRoot := range []string{backup, restored.Root} {
		copyService := newService(t, copyRoot, workspace.Options{})
		if copyRoot == backup {
			if _, err := copyService.Status(); !errors.Is(err, store.ErrProjectionMissing) {
				t.Fatalf("backup should require explicit projection rebuild: %v", err)
			}
			if err := copyService.RebuildIndex(); err != nil {
				t.Fatal(err)
			}
		}
		status, err := copyService.Status()
		if err != nil || status.ProjectID != manifest.ProjectID || status.Paragraphs != 1 {
			t.Fatalf("copy status = %+v %v", status, err)
		}
	}
}

func TestWorkspaceRestoreSharesMutationLockWithInit(t *testing.T) {
	dir := t.TempDir()
	scratch := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, scratch)
	}
	root, exported := filepath.Join(dir, "project"), filepath.Join(dir, "export")
	source := newService(t, filepath.Join(dir, "source"), workspace.Options{OutputRoots: []string{exported}})
	if _, err := source.Init(project.InitOptions{Title: "Portable source"}); err != nil {
		t.Fatal(err)
	}
	manifest, err := source.Export(exported)
	if err != nil {
		t.Fatal(err)
	}
	service := newService(t, root, workspace.Options{SourceRoots: []string{exported}})
	unlock, err := reviewlog.LockProject(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if unlock != nil {
			_ = unlock()
		}
	})
	started, restored := make(chan struct{}), make(chan error, 1)
	go func() {
		close(started)
		_, err := service.Restore(exported)
		restored <- err
	}()
	<-started
	deadline := time.After(5 * time.Second)
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
waitForSnapshot:
	for {
		select {
		case err := <-restored:
			t.Fatalf("restore returned while mutation lock was held: %v", err)
		case <-deadline:
			t.Fatal("restore did not stage its verified database")
		case <-poll.C:
			databasePaths, err := filepath.Glob(filepath.Join(scratch, "story-portable-restore-*", project.StoryDBPath))
			if err != nil {
				t.Fatal(err)
			}
			if len(databasePaths) != 0 {
				break waitForSnapshot
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, "story.toml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restore wrote configuration while mutation lock was held: %v", err)
	}
	if err := os.WriteFile(filepath.Join(exported, "durable", "database.jsonl"), []byte("changed after staging\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	unlock = nil
	select {
	case err := <-restored:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("restore did not finish after releasing the mutation lock")
	}
	if _, err := service.Init(project.InitOptions{}); !errors.Is(err, project.ErrNotEmpty) {
		t.Fatalf("init after restore = %v", err)
	}
	if p, err := service.Open(); err != nil || p.Config.ProjectID != manifest.ProjectID {
		t.Fatalf("project after restore and rejected init = %+v, %v", p, err)
	}
}

func TestWorkspaceRecoveryWorksWhenOpeningIsBlocked(t *testing.T) {
	service, _ := populated(t)
	journal := recovery.Journal{Version: 1, Kind: "import-replacement", RunID: "import-pending", State: recovery.StatePrepared, StageDir: "source/import-records/import-pending/stage", BackupDir: "source/import-records/import-pending/backup"}
	if err := recovery.Write(service.Root, journal); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Open(); !errors.Is(err, recovery.ErrRecoveryRequired) {
		t.Fatalf("open = %v", err)
	}
	before := snapshot(t, service.Root)
	if inspected, err := service.Inspect(); err != nil || !inspected.RecoveryRequired {
		t.Fatalf("pending inspection = %+v %v", inspected, err)
	}
	if !reflect.DeepEqual(before, snapshot(t, service.Root)) {
		t.Fatal("inspection repaired recovery journal")
	}
	if err := service.Recover(); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Open(); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if err := newService(t, missing, workspace.Options{}).Recover(); !errors.Is(err, project.ErrInvalidProject) {
		t.Fatalf("missing recovery = %v", err)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("recovery initialized absent root")
	}
}

func TestWorkspaceSyncPreviewAndExplicitCommit(t *testing.T) {
	service, _ := populated(t)
	chapter := filepath.Join(service.Root, "manuscript", "chapters", "ch-0001.md")
	if err := os.WriteFile(chapter, []byte("# Journey\n\nMara returns.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, service.Root)
	preview, err := service.Sync(true)
	if err != nil || preview.Committed || preview.Plan.Summary.Revised != 1 {
		t.Fatalf("sync preview = %+v %v", preview, err)
	}
	if !reflect.DeepEqual(before, snapshot(t, service.Root)) {
		t.Fatal("sync preview mutated project")
	}
	result, err := service.Sync(false)
	if err != nil || !result.Committed || result.RunID == "" {
		t.Fatalf("sync commit = %+v %v", result, err)
	}
}
