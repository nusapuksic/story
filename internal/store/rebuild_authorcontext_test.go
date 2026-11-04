package store_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/store"
)

func TestRebuildRejectsInvalidAuthorJournalBeforeMutation(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(p.Path(project.IndexPath))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.Path("author"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Path(authorcontext.RelativePath), []byte("{\"statement\":\"unversioned\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.Rebuild(p); err == nil || !strings.Contains(err.Error(), "author context") {
		t.Fatalf("Rebuild = %v, want author-context validation error", err)
	}
	after, err := os.ReadFile(p.Path(project.IndexPath))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("failed rebuild changed existing index")
	}
	if _, err := os.Stat(p.Path(project.IndexPath) + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed validation created temporary index: %v", err)
	}
}
