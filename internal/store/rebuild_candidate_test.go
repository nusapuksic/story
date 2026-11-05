package store_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/store"
)

func TestRebuildRejectsInvalidCandidateJournalsBeforeMutatingIndex(t *testing.T) {
	for _, path := range []string{candidate.Path, candidate.SelectionsPath} {
		t.Run(path, func(t *testing.T) {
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
			if err := os.WriteFile(p.Path(path), []byte("{\"version\":\"future\"}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := store.Rebuild(p); err == nil || !strings.Contains(err.Error(), "analysis candidates") {
				t.Fatalf("rebuild accepted invalid candidate journal: %v", err)
			}
			after, err := os.ReadFile(p.Path(project.IndexPath))
			if err != nil || !bytes.Equal(after, before) {
				t.Fatalf("failed rebuild changed index: %v", err)
			}
			if _, err := os.Stat(p.Path(project.IndexPath) + ".tmp"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failed preflight created temporary index: %v", err)
			}
		})
	}
}
