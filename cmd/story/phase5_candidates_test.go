package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/importmd"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/retrieval"
	"github.com/nusapuksic/story/internal/review"
)

func TestPhase5CandidateCLIReviewSelectionAndPortableRestore(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{Title: "Candidates"})
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "chapter.md")
	if err := os.WriteFile(source, []byte("# One\n\nMara returns.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := importmd.Run(p, source, importmd.Options{SingleChapter: true}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "result.json")
	start := func(force bool) analysis.StartResult {
		args := []string{"compile", "--goal", "scene-analysis"}
		if force {
			args = append(args, "--force")
		}
		data, err := phase4CLI(t, p.Dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		var started analysis.StartResult
		if err := json.Unmarshal(data, &started); err != nil {
			t.Fatal(err)
		}
		if started.NextTask == nil {
			t.Fatal("missing task")
		}
		writeInsufficientTaskResult(t, p, started.NextTask.ID, file)
		if _, err := phase4CLI(t, p.Dir, "tasks", "submit", started.NextTask.ID, "--file", file); err != nil {
			t.Fatal(err)
		}
		return started
	}
	start(false)
	records, err := candidate.Load(p.Dir)
	if err != nil || len(records) != 1 {
		t.Fatalf("publication: %d %v", len(records), err)
	}
	a := records[0]
	if _, err := phase4CLI(t, p.Dir, "review", "accept", "candidate:"+a.ID); err != nil {
		t.Fatal(err)
	}
	second := start(true)
	records, err = candidate.Load(p.Dir)
	if err != nil || len(records) != 2 {
		t.Fatalf("alternatives: %d %v", len(records), err)
	}
	b := records[1]
	data, err := phase4CLI(t, p.Dir, "analysis", "list", "--max-records", "1")
	if err != nil {
		t.Fatal(err)
	}
	var listed analysis.AnalysisList
	if err := json.Unmarshal(data, &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || listed.Items[0].ID != a.ID || listed.NextCursor == "" {
		t.Fatalf("list: %s", data)
	}
	data, err = phase4CLI(t, p.Dir, "analysis", "compare", a.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	var compared candidate.Comparison
	if err := json.Unmarshal(data, &compared); err != nil || compared.Equal {
		t.Fatalf("compare: %s %v", data, err)
	}
	if _, err := phase4CLI(t, p.Dir, "analysis", "select", b.ID, "--base-hash", "wrong"); !errors.Is(err, candidate.ErrConflict) {
		t.Fatalf("wrong base accepted: %v", err)
	}
	if _, err := phase4CLI(t, p.Dir, "analysis", "select", b.ID, "--base-hash", b.PayloadHash, "--expected-candidate", a.ID, "--expected-revision", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := phase4CLI(t, p.Dir, "analysis", "list", "--cursor", listed.NextCursor); !errors.Is(err, retrieval.ErrStaleCursor) {
		t.Fatalf("old cursor accepted: %v", err)
	}
	check := func(dir string) {
		data, err := phase4CLI(t, dir, "analysis", "show", b.ID)
		if err != nil {
			t.Fatal(err)
		}
		var view candidate.View
		if err := json.Unmarshal(data, &view); err != nil {
			t.Fatal(err)
		}
		if !view.Effective || view.ReviewStatus != "unreviewed" || view.Freshness != "fresh" {
			t.Fatalf("selected inherited review: %s", data)
		}
		data, err = phase4CLI(t, dir, "review", "show", "candidate:"+a.ID)
		if err != nil {
			t.Fatal(err)
		}
		var reviewed review.Item
		if err := json.Unmarshal(data, &reviewed); err != nil {
			t.Fatal(err)
		}
		if reviewed.Status != "accepted" {
			t.Fatal("original acceptance lost")
		}
		data, err = phase4CLI(t, dir, "context", "*")
		if err != nil {
			t.Fatal(err)
		}
		var evidence retrieval.EvidenceResponse
		if err := json.Unmarshal(data, &evidence); err != nil {
			t.Fatal(err)
		}
		if len(evidence.Analysis) != 1 || evidence.Analysis[0].CandidateID != b.ID || evidence.Analysis[0].Freshness != "fresh" {
			t.Fatalf("context did not use exact selected candidate: %s", data)
		}
		for _, missing := range evidence.MissingAnalysis {
			if missing.Kind == "scene-analysis" {
				t.Fatalf("fresh publication reported missing: %+v", missing)
			}
		}
	}
	check(p.Dir)
	exported, restored := filepath.Join(t.TempDir(), "export"), filepath.Join(t.TempDir(), "restored")
	if _, err := phase4CLI(t, p.Dir, "export", exported); err != nil {
		t.Fatal(err)
	}
	if _, err := phase4CLI(t, p.Dir, "export", "verify", exported); err != nil {
		t.Fatal(err)
	}
	if _, err := phase4CLI(t, p.Dir, "export", "restore", exported, "--into", restored); err != nil {
		t.Fatal(err)
	}
	check(restored)
	if _, err := phase4CLI(t, restored, "tasks", "submit", second.NextTask.ID, "--file", file); err != nil {
		t.Fatal(err)
	}
	restoredRecords, err := candidate.Load(restored)
	if err != nil || len(restoredRecords) != 2 || restoredRecords[1].ID != b.ID {
		t.Fatalf("restore/retry duplicated candidate: %v %v", restoredRecords, err)
	}
}
