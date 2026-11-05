package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/importmd"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/retrieval"
)

func phase4CLI(t *testing.T, dir string, args ...string) ([]byte, error) {
	t.Helper()
	oldFlags, oldStdout := flags, os.Stdout
	f, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	defer func() { flags, os.Stdout = oldFlags, oldStdout }()
	os.Stdout = f
	root := newRootCmd()
	root.SetArgs(append([]string{"--project", dir, "--json"}, args...))
	err = root.Execute()
	if _, seekErr := f.Seek(0, 0); seekErr != nil {
		t.Fatal(seekErr)
	}
	data, readErr := io.ReadAll(f)
	if readErr != nil {
		t.Fatal(readErr)
	}
	return data, err
}

func TestPhase4HostWorkflowAndTaskIsolation(t *testing.T) {
	p, err := project.Init(filepath.Join(t.TempDir(), "project"), project.InitOptions{Title: "Host workflow"})
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "chapter.md")
	if err := os.WriteFile(source, []byte("# Chapter\n\nMira refuses the crown.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := importmd.Run(p, source, importmd.Options{SingleChapter: true}); err != nil {
		t.Fatal(err)
	}
	entry, err := authorcontext.Apply(p.Dir, authorcontext.Proposal{Action: "create", Kind: "intent", Text: "Mira wants the crown."}, authorcontext.Authorization{Actor: "author", Source: "explicit workflow approval"})
	if err != nil {
		t.Fatal(err)
	}
	for _, basis := range []string{"manuscript", "both"} {
		data, err := phase4CLI(t, p.Dir, "context", "Mira", "--basis", basis)
		if err != nil {
			t.Fatal(err)
		}
		var evidence retrieval.EvidenceResponse
		if err := json.Unmarshal(data, &evidence); err != nil {
			t.Fatalf("decode evidence: %s: %v", data, err)
		}
		if len(evidence.ManuscriptEvidence) != 1 || evidence.ManuscriptEvidence[0].ParagraphRevisionID == "" {
			t.Fatalf("missing revision evidence: %#v", evidence)
		}
		if (basis == "manuscript" && len(evidence.AuthorContext) != 0) || (basis == "both" && len(evidence.AuthorContext) != 1) {
			t.Fatalf("basis separation: %#v", evidence)
		}
		sig, err := manuscriptSignature(p)
		if err != nil || sig != evidence.SourceSignature {
			t.Fatalf("task/evidence signatures differ: %s %s %v", sig, evidence.SourceSignature, err)
		}
	}
	// Neither the catalog nor a plan may allocate a run or task.
	for _, args := range [][]string{{"compile"}, {"compile", "--plan", "--goal", "scene-analysis", "--author-context"}} {
		if _, err := phase4CLI(t, p.Dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	start := func(author bool) (manuscriptrepo.Run, manuscriptrepo.Task) {
		args := []string{"compile", "--goal", "scene-analysis"}
		if author {
			args = append(args, "--author-context")
		}
		data, err := phase4CLI(t, p.Dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Run     manuscriptrepo.Run  `json:"run"`
			Task    manuscriptrepo.Task `json:"next_task"`
			Created bool                `json:"created"`
		}
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatalf("decode run %s: %v", data, err)
		}
		if !result.Created || result.Task.ID == "" {
			t.Fatalf("preview allocated work or compile issued no task: %s", data)
		}
		return result.Run, result.Task
	}
	dependent, dependentTask := start(true)
	_, independentTask := start(false)
	_, err = authorcontext.Apply(p.Dir, authorcontext.Proposal{Action: "revise", EntryID: entry.ID, BaseRevisionID: entry.RevisionID, Text: "Mira will decline the crown."}, authorcontext.Authorization{Actor: "author", Source: "explicit revised workflow approval"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := phase4CLI(t, p.Dir, "tasks", "next", dependent.ID); !errors.Is(err, errStaleTaskContext) {
		t.Fatalf("stale next: %v", err)
	}
	file := filepath.Join(t.TempDir(), "result.json")
	writeInsufficientTaskResult(t, p, independentTask.ID, file)
	if _, err := phase4CLI(t, p.Dir, "tasks", "submit", dependentTask.ID, "--file", file); !errors.Is(err, errStaleTaskContext) {
		t.Fatalf("stale submit: %v", err)
	}
	if _, err := phase4CLI(t, p.Dir, "tasks", "submit", independentTask.ID, "--file", file); err != nil {
		t.Fatalf("unrelated run rejected: %v", err)
	}
	// Completed retries remain idempotent even when their context later changes.
	data, err := phase4CLI(t, p.Dir, "compile", "--goal", "chapter-summary", "--author-context")
	if err != nil {
		t.Fatal(err)
	}
	var completed struct {
		Task manuscriptrepo.Task `json:"next_task"`
	}
	if err := json.Unmarshal(data, &completed); err != nil {
		t.Fatal(err)
	}
	writeInsufficientTaskResult(t, p, completed.Task.ID, file)
	if _, err := phase4CLI(t, p.Dir, "tasks", "submit", completed.Task.ID, "--file", file); err != nil {
		t.Fatal(err)
	}
	if _, err := authorcontext.Apply(p.Dir, authorcontext.Proposal{Action: "create", Kind: "editorial_question", Text: "Should the throne remain empty?"}, authorcontext.Authorization{Actor: "author", Source: "explicit question approval"}); err != nil {
		t.Fatal(err)
	}
	if _, err := phase4CLI(t, p.Dir, "tasks", "submit", completed.Task.ID, "--file", file); err != nil {
		t.Fatalf("completed retry failed: %v", err)
	}
	if err := os.WriteFile(file, []byte(`{"outcome":"ambiguous"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := phase4CLI(t, p.Dir, "tasks", "submit", completed.Task.ID, "--file", file); err == nil {
		t.Fatal("different completed payload accepted")
	}
}

func writeInsufficientTaskResult(t *testing.T, p *project.Project, taskID, file string) {
	t.Helper()
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	task, err := repo.TaskByID(taskID)
	repo.Close()
	if err != nil {
		t.Fatal(err)
	}
	c, err := analysis.DecodeContract(task.ContractJSON)
	if err != nil {
		t.Fatal(err)
	}
	collection := map[string]string{"scene-analysis": "scenes", "chapter-summary": "claims", "book-summary": "claims", "character-map": "characters", "role-analysis": "roles", "semantic-review": "findings"}[c.Kind]
	payload := map[string]any{collection: []any{}}
	if c.Kind == "chapter-summary" || c.Kind == "book-summary" {
		payload["summary"] = ""
	}
	result := map[string]any{"version": analysis.ResultVersion, "kind": c.Kind, "outcome": "insufficient_evidence", "citations": []any{}, "payload": payload}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
}
