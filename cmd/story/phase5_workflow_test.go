package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/importmd"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
)

func TestPhase5CLIExplicitClosureResumeContractsAndNoInference(t *testing.T) {
	var attempts atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		http.Error(w, "inference is forbidden", 500)
	}))
	defer endpoint.Close()
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{Title: "Phase5 host"})
	if err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	for i, text := range []string{"Mara arrives.", "Mara leaves."} {
		if err := os.WriteFile(filepath.Join(source, "0"+strconv.Itoa(i+1)+".md"), []byte("# Chapter "+strconv.Itoa(i+1)+"\n\n"+text+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := importmd.Run(p, source, importmd.Options{}); err != nil {
		t.Fatal(err)
	}
	// Legacy settings remain parseable provenance; exercising the complete
	// public task loop must make zero requests to their reachable endpoint.
	f, err := os.OpenFile(p.Path("story.toml"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	legacy := "\n[decision]\nbase_url = " + strconv.Quote(endpoint.URL) + "\nenglish_model = \"old\"\n[llm]\ndefault_provider = \"old\"\n[llm.providers.old]\ntype = \"openai-compatible\"\nbase_url = " + strconv.Quote(endpoint.URL+"/v1") + "\n[llm.roles.extraction]\nprovider = \"old\"\nmodel = \"old\"\n"
	if _, err := f.WriteString(legacy); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	for _, args := range [][]string{{"compile"}, {"context", "Mara"}, {"sync", "--dry-run"}} {
		if _, err := phase4CLI(t, p.Dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	data, err := phase4CLI(t, p.Dir, "compile", "--plan", "--goal", "book-summary", "--chapter", "ch-0001")
	if err != nil {
		t.Fatal(err)
	}
	var plan analysis.Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	if plan.RequiredScopeExpansion == nil || len(plan.Tasks) != 0 {
		t.Fatalf("implicit scope expansion: %s", data)
	}
	if _, err := phase4CLI(t, p.Dir, "compile", "--goal", "book-summary", "--chapter", "ch-0001"); !errors.Is(err, analysis.ErrScopeExpansion) {
		t.Fatalf("scope guard: %v", err)
	}
	db, err := sql.Open("sqlite", p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM analysis_tasks`).Scan(&count); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	if count != 0 {
		t.Fatalf("read-only/scope-error paths created %d tasks", count)
	}
	data, err = phase4CLI(t, p.Dir, "compile", "--goal", "book-summary", "--chapter", "ch-0001", "--expand-scope")
	if err != nil {
		t.Fatal(err)
	}
	var started analysis.StartResult
	if err := json.Unmarshal(data, &started); err != nil {
		t.Fatal(err)
	}
	if started.Run.Status != manuscriptrepo.RunStatusIssued || started.NextTask == nil || started.NextTask.Contract == nil {
		t.Fatalf("incomplete issuance envelope: %s", data)
	}
	file := filepath.Join(t.TempDir(), "result.json")
	seen := 0
	for task := started.NextTask; task != nil; {
		seen++
		if seen > 5 {
			t.Fatal("duplicate or unexpected work")
		}
		data, err := phase4CLI(t, p.Dir, "compile", "--resume", started.Run.ID)
		if err != nil {
			t.Fatal(err)
		}
		var resumed struct {
			NextTask *analysis.TaskView `json:"next_task"`
		}
		if err := json.Unmarshal(data, &resumed); err != nil {
			t.Fatal(err)
		}
		if resumed.NextTask == nil || resumed.NextTask.ID != task.ID {
			t.Fatalf("resume did not retain outstanding task: %s", data)
		}
		writeInsufficientTaskResult(t, p, task.ID, file)
		if _, err := phase4CLI(t, p.Dir, "tasks", "submit", task.ID, "--file", file, "--key", "attempt-"+task.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := phase4CLI(t, p.Dir, "tasks", "submit", task.ID, "--file", file, "--key", "attempt-"+task.ID); err != nil {
			t.Fatal(err)
		}
		data, err = phase4CLI(t, p.Dir, "tasks", "next", started.Run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &resumed); err != nil {
			t.Fatal(err)
		}
		task = resumed.NextTask
	}
	if seen != 5 {
		t.Fatalf("minimal two-chapter book closure issued %d tasks", seen)
	}
	data, err = phase4CLI(t, p.Dir, "compile", "--plan", "--goal", "book-summary")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Tasks) != 0 {
		t.Fatalf("fresh chapter summaries not reused: %s", data)
	}
	if attempts.Load() != 0 {
		t.Fatalf("public workflow attempted %d inference calls", attempts.Load())
	}
}
