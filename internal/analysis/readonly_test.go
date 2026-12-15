package analysis

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"testing"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/retrieval"
)

func TestAnalysisReadsReportStorageUpgradeWithoutRepair(t *testing.T) {
	p, err := project.Init(t.TempDir(), project.InitOptions{Title: "Read-only analysis"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM schema_migrations WHERE version = ?`, manuscriptrepo.CurrentSchemaVersion); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	s := New(p)
	reads := map[string]func() error{
		"plan":                   func() error { _, err := s.Plan(Request{Goals: []string{"scene-analysis"}}); return err },
		"status":                 func() error { _, err := s.Status("run"); return err },
		"candidate freshness":    func() error { _, err := s.CandidateFreshness(candidate.Record{}); return err },
		"candidate list":         func() error { _, err := s.ListCandidates(AnalysisListOptions{}); return err },
		"context":                func() error { _, err := s.Context("*", retrieval.EvidenceOptions{}); return err },
		"publication validation": s.ValidatePublications,
		"context validation":     func() error { return s.ValidateContext("run") },
	}
	for name, read := range reads {
		if err := read(); !errors.Is(err, manuscriptrepo.ErrStorageUpgradeRequired) {
			t.Errorf("%s did not require explicit upgrade: %v", name, err)
		}
	}
	after, err := os.ReadFile(p.Path(project.StoryDBPath))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("analysis read modified old storage: %v", err)
	}
	if _, err := os.Stat(p.Path(project.IndexPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("analysis reads created projection: %v", err)
	}
}
