package portable

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
)

func TestExportVerifyRestoreRoundTrip(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	p, err := project.Init(source, project.InitOptions{Title: "Portable Story"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authorcontext.Apply(p.Dir, authorcontext.Proposal{Action: "create", Kind: "intent", Text: "draft intent"}, authorcontext.Authorization{Actor: "author", Source: "explicit test instruction"}); err != nil {
		t.Fatal(err)
	}
	exportDir := filepath.Join(t.TempDir(), "export")
	manifest, err := Export(p, exportDir)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if manifest.Format != FormatVersion || manifest.Files["author/context.jsonl"] == "" {
		t.Fatalf("manifest = %#v", manifest)
	}
	if _, ok := manifest.Files[project.StoryDBPath]; ok {
		t.Fatal("portable export must not embed story.sqlite")
	}
	if manifest.Files[durableJSONLPath] == "" || manifest.Counts["project_metadata"] != 2 {
		t.Fatalf("durable JSONL manifest = %#v", manifest)
	}
	verified, err := Verify(exportDir)
	if err != nil || verified.ProjectID != p.Config.ProjectID {
		t.Fatalf("Verify = %#v, %v", verified, err)
	}
	restored, err := Restore(exportDir, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.Config.ProjectID != p.Config.ProjectID {
		t.Fatalf("restored project id = %s", restored.Config.ProjectID)
	}
	if _, err := os.Stat(restored.Path(project.IndexPath)); err != nil {
		t.Fatalf("restored index not rebuilt: %v", err)
	}
	originalContext, err := os.ReadFile(p.Path(authorcontext.RelativePath))
	if err != nil {
		t.Fatal(err)
	}
	restoredContext, err := os.ReadFile(restored.Path(authorcontext.RelativePath))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(originalContext, restoredContext) {
		t.Fatal("restore changed the canonical author journal")
	}
}

func TestExportRejectsInvalidAuthorJournalBeforeCreatingDestination(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "source"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.Path("author"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Path(authorcontext.RelativePath), []byte("{\"statement\":\"unversioned\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "export")
	if _, err := Export(p, destination); err == nil {
		t.Fatal("Export accepted an invalid author journal")
	}
	if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Export mutated destination: %v", err)
	}
}

func TestVerifyRejectsInvalidAuthorJournalWithCorrectHash(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "source"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "export")
	manifest, err := Export(p, destination)
	if err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(destination, filepath.FromSlash(authorcontext.RelativePath))
	if err := os.MkdirAll(filepath.Dir(journal), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journal, []byte("{\"statement\":\"unversioned\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(journal)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Files[authorcontext.RelativePath] = hash
	if err := writeManifest(destination, manifest); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(destination); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("Verify = %v, want invalid export", err)
	}
	into := filepath.Join(t.TempDir(), "restored")
	if _, err := Restore(destination, into); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("Restore = %v, want invalid export", err)
	}
	if _, err := os.Stat(into); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Restore mutated destination: %v", err)
	}
}

func TestPortableJSONLPreservesIssuedTasks(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	p, err := project.Init(source, project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	run, _, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: "request", Goal: "scene-analysis", ScopeJSON: `{}`, SourceSignature: "source", Tasks: []manuscriptrepo.TaskDefinition{{Signature: "task", Instruction: "work"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.NextTask(run.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	exportDir := filepath.Join(t.TempDir(), "export")
	if _, err := Export(p, exportDir); err != nil {
		t.Fatal(err)
	}
	restored, err := Restore(exportDir, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	repo, err = manuscriptrepo.Open(restored.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	status, err := repo.Status(run.ID)
	if err != nil || status.TaskCounts.Issued != 1 {
		t.Fatalf("restored task status = %#v, %v", status, err)
	}
}

func TestVerifyRejectsChangedPayloadAndRestoreRejectsNonemptyDestination(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	p, err := project.Init(source, project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	exportDir := filepath.Join(t.TempDir(), "export")
	if _, err := Export(p, exportDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exportDir, "story.toml"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(exportDir); !errors.Is(err, ErrInvalidExport) {
		t.Fatalf("Verify error = %v, want invalid export", err)
	}
	validExport := filepath.Join(t.TempDir(), "valid-export")
	if _, err := Export(p, validExport); err != nil {
		t.Fatal(err)
	}

	into := filepath.Join(t.TempDir(), "nonempty")
	if err := os.MkdirAll(into, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(into, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(validExport, into); !errors.Is(err, project.ErrNotEmpty) {
		t.Fatalf("Restore error = %v, want destination not empty", err)
	}
}

func TestBackupCopiesDurableAndCanonicalFiles(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	p, err := project.Init(source, project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.Path("author"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Path("author/context.jsonl"), []byte("note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	if err := Backup(p, backup); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"story.toml", project.StoryDBPath, "author/context.jsonl"} {
		if _, err := os.Stat(filepath.Join(backup, rel)); err != nil {
			t.Errorf("backup missing %s: %v", rel, err)
		}
	}
}
