package analysis

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/portable"
	"github.com/nusapuksic/story/internal/project"
)

func servicePayload(t *testing.T, c Contract) []byte {
	t.Helper()
	if len(c.AllowedEvidence) == 0 {
		t.Fatal("fixture task has no allowed evidence")
	}
	return servicePayloadWithCitation(t, c, c.AllowedEvidence[0])
}

func servicePayloadWithCitation(t *testing.T, c Contract, ref Citation) []byte {
	t.Helper()
	refs := []Citation{ref}
	var payload any
	switch c.Kind {
	case "scene-analysis":
		payload = map[string]any{"scenes": []any{map[string]any{"start_paragraph_id": ref.ParagraphID, "end_paragraph_id": c.AllowedEvidence[len(c.AllowedEvidence)-1].ParagraphID, "title": "The encounter", "summary": "Mara acts.", "evidence": refs}}}
	case "chapter-summary", "book-summary":
		payload = map[string]any{"summary": "Mara acts.", "claims": []any{map[string]any{"statement": "Mara acts.", "evidence": refs}}}
	case "character-map":
		payload = map[string]any{"characters": []any{map[string]any{"name": "Mara", "aliases": []string{}, "description": "A visitor.", "evidence": refs}}}
	case "role-analysis":
		payload = map[string]any{"roles": []any{map[string]any{"name": "Mara", "role": "visitor", "explanation": "She arrives.", "evidence": refs}}}
	case "semantic-review":
		payload = map[string]any{"findings": []any{map[string]any{"category": "continuity", "statement": "Mara acts.", "evidence": refs}}}
	default:
		t.Fatalf("unexpected task kind %s", c.Kind)
	}
	return resultBytes(t, map[string]any{"version": ResultVersion, "kind": c.Kind, "outcome": "supported", "citations": refs, "payload": payload, "executor": map[string]any{"host": "integration-test"}})
}

func startServiceTask(t *testing.T, svc *Service, request Request) StartResult {
	t.Helper()
	started, err := svc.Start(request)
	if err != nil {
		t.Fatal(err)
	}
	if started.NextTask == nil || started.NextTask.Contract == nil {
		t.Fatalf("expected an issued contracted task: %#v", started)
	}
	return started
}

func TestServiceCompletesEveryGoalAndBindsPublishedPrerequisites(t *testing.T) {
	p, _ := inputProject(t)
	svc := New(p)
	request := Request{Goals: Goals()}
	plan, err := svc.Plan(request)
	if err != nil || len(plan.Tasks) != 11 || plan.Mutating {
		t.Fatalf("full plan: %#v %v", plan, err)
	}
	db, err := sql.Open("sqlite", p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM analysis_runs`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if count != 0 {
		t.Fatal("read-only plan created a run")
	}
	started := startServiceTask(t, svc, request)
	accepted := map[string][]byte{}
	kinds := map[string]bool{}
	for task := started.NextTask; task != nil; {
		if _, duplicate := accepted[task.ID]; duplicate {
			t.Fatalf("task issued twice after completion: %s", task.ID)
		}
		repeated, err := New(p).Next(started.Run.ID)
		if err != nil || repeated == nil || repeated.ID != task.ID || repeated.Signature != task.Signature || repeated.ContractJSON != task.ContractJSON {
			t.Fatalf("repeated next changed issued inputs: %#v %v", repeated, err)
		}
		status, err := svc.Status(started.Run.ID)
		if err != nil || status.TaskCounts.Issued != 1 {
			t.Fatalf("one-issued invariant: %#v %v", status, err)
		}
		c := task.Contract
		for _, dep := range c.Dependencies {
			previous, ok := accepted[dep.TaskID]
			canonical, payloadHash, err := candidate.HashPayload(previous)
			if err != nil {
				t.Fatal(err)
			}
			if !ok || dep.Signature == "" || dep.CandidateID == "" || dep.PayloadHash != payloadHash || !bytes.Equal(dep.Payload, canonical) {
				t.Fatalf("unbound or incorrect prerequisite: %#v", dep)
			}
		}
		payload := servicePayload(t, *c)
		if err := svc.Submit(task.ID, "submission-"+task.ID, payload); err != nil {
			t.Fatalf("submit %s: %v", c.LogicalKey, err)
		}
		status, err = svc.Status(started.Run.ID)
		if err != nil || status.TaskCounts.Issued != 0 {
			t.Fatalf("submission automatically issued another task: %#v %v", status, err)
		}
		accepted[task.ID], kinds[c.Kind] = payload, true
		task, err = svc.Next(started.Run.ID)
		if err != nil {
			t.Fatalf("advance: %v", err)
		}
	}
	status, err := svc.Status(started.Run.ID)
	if err != nil || status.Run.Status != manuscriptrepo.RunStatusCompleted || status.TaskCounts.Completed != 11 || len(kinds) != 6 {
		t.Fatalf("completed closure: %#v kinds=%v %v", status, kinds, err)
	}
	reuse, err := svc.Plan(Request{Goals: []string{"book-summary"}})
	if err != nil || len(reuse.Tasks) != 0 || len(reuse.Outputs) != 5 {
		t.Fatalf("book did not reuse fresh chapters: %#v %v", reuse, err)
	}
	for _, output := range reuse.Outputs {
		if output.State != "fresh" || output.TaskID == "" {
			t.Fatalf("fresh output metadata: %#v", output)
		}
	}
}

func TestServiceScopeExpansionIsExplicitAndMatchingStartResumes(t *testing.T) {
	p, _ := inputProject(t)
	svc := New(p)
	request := Request{Goals: []string{"book-summary"}, ChapterID: "ch-0001"}
	plan, err := svc.Plan(request)
	if err != nil || plan.RequiredScopeExpansion == nil || len(plan.Tasks) != 0 {
		t.Fatalf("restricted book plan silently expanded: %#v %v", plan, err)
	}
	if _, err := svc.Start(request); !errors.Is(err, ErrScopeExpansion) {
		t.Fatalf("restricted book start: %v", err)
	}
	db, err := sql.Open("sqlite", p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM analysis_runs`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if count != 0 {
		t.Fatal("scope expansion error created a durable run")
	}
	request.ExpandScope = true
	started := startServiceTask(t, svc, request)
	retried, err := New(p).Start(request)
	if err != nil || retried.Created || retried.Run.ID != started.Run.ID || retried.NextTask == nil || retried.NextTask.ID != started.NextTask.ID {
		t.Fatalf("matching start did not resume issued task: %#v %v", retried, err)
	}
	if err := svc.Submit(started.NextTask.ID, "first", servicePayload(t, *started.NextTask.Contract)); err != nil {
		t.Fatal(err)
	}
	retried, err = New(p).Start(request)
	if err != nil || retried.Created || retried.Run.ID != started.Run.ID || retried.NextTask == nil || retried.NextTask.ID == started.NextTask.ID || retried.NextTask.Contract.Kind != "chapter-summary" {
		t.Fatalf("matching start did not resume after progress: %#v %v", retried, err)
	}
}

func TestServiceRefreshCreatesDistinctRunsAndPreservesOriginalResult(t *testing.T) {
	p, _ := inputProject(t)
	svc := New(p)
	request := Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"}
	original := startServiceTask(t, svc, request)
	if err := svc.Submit(original.NextTask.ID, "original", servicePayload(t, *original.NextTask.Contract)); err != nil {
		t.Fatal(err)
	}
	request.Force = true
	first := startServiceTask(t, svc, request)
	if err := svc.Submit(first.NextTask.ID, "alternative", servicePayload(t, *first.NextTask.Contract)); err != nil {
		t.Fatal(err)
	}
	second := startServiceTask(t, svc, request)
	if first.Run.ID == second.Run.ID || first.Run.ID == original.Run.ID || second.Run.ID == original.Run.ID {
		t.Fatal("forced refresh reused a prior run")
	}
	request.Force = false
	plan, err := svc.Plan(request)
	if err != nil || len(plan.Tasks) != 0 || len(plan.Outputs) != 1 || plan.Outputs[0].TaskID != original.NextTask.ID {
		t.Fatalf("alternative replaced original effective result: %#v %v", plan, err)
	}
}

func TestServiceScopesSourceAndContextInvalidation(t *testing.T) {
	p, chapters := inputProject(t)
	svc := New(p)
	changed := startServiceTask(t, svc, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"})
	unrelated := startServiceTask(t, svc, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0002"})
	chapters[0].Blocks[0].Text = "Mara stopped."
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapters[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Next(changed.Run.ID); !errors.Is(err, ErrStaleInputs) {
		t.Fatalf("edited issued task stayed valid: %v", err)
	}
	if err := svc.Submit(changed.NextTask.ID, "stale", servicePayload(t, *changed.NextTask.Contract)); !errors.Is(err, ErrStaleInputs) {
		t.Fatalf("edited source accepted: %v", err)
	}
	if err := svc.Submit(unrelated.NextTask.ID, "unrelated", servicePayload(t, *unrelated.NextTask.Contract)); err != nil {
		t.Fatalf("unrelated edit invalidated task: %v", err)
	}
	dependent := startServiceTask(t, svc, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0002", AuthorContext: true})
	independent := startServiceTask(t, svc, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0002", Force: true})
	if _, err := authorcontext.Apply(p.Dir, authorcontext.Proposal{Action: "create", Kind: "intent", Text: "Mara remains uncertain."}, authorcontext.Authorization{Actor: "author", Source: "explicit test instruction"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Next(dependent.Run.ID); !errors.Is(err, ErrStaleContext) {
		t.Fatalf("dependent context stayed valid: %v", err)
	}
	if err := svc.Submit(dependent.NextTask.ID, "stale-context", servicePayload(t, *dependent.NextTask.Contract)); !errors.Is(err, ErrStaleContext) {
		t.Fatalf("edited author context accepted: %v", err)
	}
	if err := svc.Submit(independent.NextTask.ID, "independent", servicePayload(t, *independent.NextTask.Contract)); err != nil {
		t.Fatalf("author edit invalidated manuscript-only task: %v", err)
	}
	status, err := svc.Status(dependent.Run.ID)
	if err != nil || status.TaskCounts.Issued != 1 || status.Tasks[0].Freshness != "stale" {
		t.Fatalf("stale failure mutated task: %#v %v", status, err)
	}
}

func TestServiceRejectsForeignRevisionsAndPreservesRetriesAfterEdits(t *testing.T) {
	p, chapters := inputProject(t)
	svc := New(p)
	local := startServiceTask(t, svc, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"})
	other := startServiceTask(t, svc, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0002"})
	ref := local.NextTask.Contract.AllowedEvidence[0]
	ref.ParagraphRevisionID = other.NextTask.Contract.AllowedEvidence[0].ParagraphRevisionID
	if err := svc.Submit(local.NextTask.ID, "bad", servicePayloadWithCitation(t, *local.NextTask.Contract, ref)); err == nil {
		t.Fatal("foreign paragraph revision accepted")
	}
	status, err := svc.Status(local.Run.ID)
	if err != nil || status.TaskCounts.Issued != 1 || status.TaskCounts.Completed != 0 {
		t.Fatalf("bad submission completed task: %#v %v", status, err)
	}
	payload := servicePayload(t, *local.NextTask.Contract)
	if err := svc.Submit(local.NextTask.ID, "key", payload); err != nil {
		t.Fatal(err)
	}
	chapters[0].Blocks[0].Text = "Mara stopped."
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapters[0]); err != nil {
		t.Fatal(err)
	}
	if err := New(p).Submit(local.NextTask.ID, "key", payload); err != nil {
		t.Fatalf("exact retry after source edit: %v", err)
	}
	changed := append([]byte{}, payload...)
	changed = append(changed, ' ')
	if err := svc.Submit(local.NextTask.ID, "key", changed); !errors.Is(err, manuscriptrepo.ErrSignatureConflict) {
		t.Fatalf("same key changed bytes: %v", err)
	}
}

func TestServiceCancellationAndLegacyIssuedTaskRemainExplicit(t *testing.T) {
	p, _ := inputProject(t)
	svc := New(p)
	started := startServiceTask(t, svc, Request{Goals: []string{"chapter-summary"}, ChapterID: "ch-0001"})
	if err := svc.Cancel(started.Run.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Cancel(started.Run.ID); err != nil {
		t.Fatalf("cancel retry: %v", err)
	}
	if task, err := New(p).Next(started.Run.ID); err != nil || task != nil {
		t.Fatalf("cancelled run issued work: %#v %v", task, err)
	}
	if err := svc.Submit(started.NextTask.ID, "late", servicePayload(t, *started.NextTask.Contract)); !errors.Is(err, manuscriptrepo.ErrInvalidState) {
		t.Fatalf("cancelled task accepted: %v", err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	legacy, _, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: "legacy", Goal: "scene-analysis", ScopeJSON: `{}`, SourceSignature: "legacy-source", Tasks: []manuscriptrepo.TaskDefinition{{Signature: "legacy-task", Instruction: "legacy generic work"}}})
	if err != nil {
		t.Fatal(err)
	}
	issued, err := repo.NextTask(legacy.ID)
	if err != nil {
		t.Fatal(err)
	}
	repo.Close()
	task, err := New(p).Next(legacy.ID)
	if err != nil || task == nil || task.ID != issued.ID || task.Contract != nil || task.Signature != issued.Signature {
		t.Fatalf("legacy resume: %#v %v", task, err)
	}
	if err := svc.Submit(task.ID, "legacy-key", []byte(`{"outcome":"ambiguous"}`)); err != nil {
		t.Fatalf("legacy submit: %v", err)
	}
}

func TestServiceResumesIssuedDependencyContractAfterPortableRestore(t *testing.T) {
	p, _ := inputProject(t)
	svc := New(p)
	started := startServiceTask(t, svc, Request{Goals: []string{"chapter-summary"}, ChapterID: "ch-0001"})
	if err := svc.Submit(started.NextTask.ID, "scene", servicePayload(t, *started.NextTask.Contract)); err != nil {
		t.Fatal(err)
	}
	issued, err := svc.Next(started.Run.ID)
	if err != nil || issued == nil || issued.Contract.Kind != "chapter-summary" {
		t.Fatalf("summary: %#v %v", issued, err)
	}
	directory := filepath.Join(t.TempDir(), "export")
	if _, err := portable.Export(p, directory); err != nil {
		t.Fatal(err)
	}
	restored, err := portable.Restore(directory, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := New(restored).Next(started.Run.ID)
	if err != nil || resumed == nil || resumed.ID != issued.ID || resumed.Signature != issued.Signature || resumed.ContractJSON != issued.ContractJSON {
		t.Fatalf("restored issued contract: %#v %v", resumed, err)
	}
	if !json.Valid([]byte(resumed.ContractJSON)) || len(resumed.Contract.Dependencies) != 1 || len(resumed.Contract.Dependencies[0].Payload) == 0 {
		t.Fatal("restore lost bound prerequisite")
	}
	if err := New(restored).Submit(resumed.ID, "summary", servicePayload(t, *resumed.Contract)); err != nil {
		t.Fatal(err)
	}
	status, err := New(restored).Status(started.Run.ID)
	if err != nil || status.Run.Status != manuscriptrepo.RunStatusCompleted {
		t.Fatalf("restored completion: %#v %v", status, err)
	}
}
