package analysis

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
)

func safetyResult(t *testing.T, contract Contract, title string) []byte {
	t.Helper()
	ref := contract.AllowedEvidence[0]
	result := map[string]any{
		"version": ResultVersion, "kind": contract.Kind, "outcome": "supported", "citations": []Citation{ref},
		"payload": map[string]any{"scenes": []any{map[string]any{
			"start_paragraph_id": ref.ParagraphID, "end_paragraph_id": contract.AllowedEvidence[len(contract.AllowedEvidence)-1].ParagraphID,
			"title": title, "summary": "Mara starts.", "evidence": []Citation{ref},
		}}},
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestServiceEquivalentGoalRequestsReuseCanonicalRun(t *testing.T) {
	for _, goals := range [][]string{{"chapter-summary", "scene-analysis"}, {"scene-analysis", "chapter-summary", "scene-analysis"}} {
		p, _ := inputProject(t)
		service := New(p)
		first, err := service.Start(Request{Goals: []string{"scene-analysis", "chapter-summary"}, ChapterID: "ch-0001"})
		if err != nil {
			t.Fatal(err)
		}
		retry, err := service.Start(Request{Goals: goals, ChapterID: "ch-0001"})
		if err != nil {
			t.Fatalf("equivalent goal set %v failed: %v", goals, err)
		}
		if retry.Created || retry.Run.ID != first.Run.ID || retry.NextTask.ID != first.NextTask.ID {
			t.Fatalf("matching request did not resume: first=%+v retry=%+v", first, retry)
		}
	}
}

func TestServiceConcurrentSubmissionRetriesRemainOneCanonicalResult(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(map[bool]string{false: "identical", true: "conflicting"}[different], func(t *testing.T) {
			p, _ := inputProject(t)
			service := New(p)
			started, err := service.Start(Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"})
			if err != nil {
				t.Fatal(err)
			}
			task := started.NextTask
			payloads := [][]byte{safetyResult(t, *task.Contract, "The start"), safetyResult(t, *task.Contract, "The start")}
			if different {
				payloads[1] = safetyResult(t, *task.Contract, "An alternative title")
			}
			var wg sync.WaitGroup
			errs := make(chan error, 2)
			for _, payload := range payloads {
				wg.Add(1)
				go func(data []byte) { defer wg.Done(); errs <- service.Submit(task.ID, "one-key", data) }(payload)
			}
			wg.Wait()
			close(errs)
			accepted, conflicts := 0, 0
			for err := range errs {
				if err == nil {
					accepted++
				} else if errors.Is(err, manuscriptrepo.ErrSignatureConflict) {
					conflicts++
				} else {
					t.Fatal(err)
				}
			}
			if different && (accepted != 1 || conflicts != 1) {
				t.Fatalf("accepted=%d conflicts=%d", accepted, conflicts)
			}
			if !different && (accepted != 2 || conflicts != 0) {
				t.Fatalf("accepted=%d conflicts=%d", accepted, conflicts)
			}
			repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
			if err != nil {
				t.Fatal(err)
			}
			defer repo.Close()
			results, err := repo.CompletedTaskResults()
			if err != nil || len(results) != 1 {
				t.Fatalf("results=%d err=%v", len(results), err)
			}
		})
	}
}

func TestServiceRejectedSubmissionsPreserveIssuedTaskAndConfiguredByteCap(t *testing.T) {
	p, _ := inputProject(t)
	p.Config.Task.SubmissionLimitBytes = 1024
	service := New(p)
	started, err := service.Start(Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"})
	if err != nil {
		t.Fatal(err)
	}
	task := started.NextTask
	if task.Contract.MaxSubmissionBytes != 1024 {
		t.Fatalf("issued cap=%d", task.Contract.MaxSubmissionBytes)
	}
	large := safetyResult(t, *task.Contract, strings.Repeat("a", 1024))
	if len(large) <= 1024 {
		t.Fatal("oversized fixture is not oversized")
	}
	valid := safetyResult(t, *task.Contract, "The start")
	duplicate := strings.Replace(string(valid), `"kind":"scene-analysis"`, `"kind":"scene-analysis","kind":"scene-analysis"`, 1)
	for _, invalid := range [][]byte{large, []byte(duplicate)} {
		if err := service.Submit(task.ID, "invalid", invalid); err == nil {
			t.Fatal("accepted invalid payload")
		}
		next, err := service.Next(started.Run.ID)
		if err != nil || next == nil || next.ID != task.ID {
			t.Fatalf("invalid submission advanced task: %+v %v", next, err)
		}
	}
	if err := service.Submit(task.ID, "valid", valid); err != nil {
		t.Fatalf("corrected submission: %v", err)
	}
}

func TestServiceUnrelatedSyncPreservesIssuedHistoricalEvidenceAndReuse(t *testing.T) {
	p, chapters := inputProject(t)
	service := New(p)
	request := Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"}
	started, err := service.Start(request)
	if err != nil {
		t.Fatal(err)
	}
	issued := started.NextTask
	oldRef := issued.Contract.AllowedEvidence[0]
	chapters[1].Blocks[0].Text = "Elias leaves."
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapters[1]); err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CommitSync(manuscriptrepo.SyncInput{Signature: "safety-unrelated-sync", MatchingPolicyVersion: "test", Chapters: chapters}); err != nil {
		repo.Close()
		t.Fatal(err)
	}
	_, refs, err := repo.EvidenceSnapshot()
	repo.Close()
	if err != nil {
		t.Fatal(err)
	}
	if refs[0].SourceRevisionID == oldRef.SourceRevisionID {
		t.Fatal("fixture did not refresh source occurrences")
	}
	resumed, err := service.Next(started.Run.ID)
	if err != nil || resumed.Contract.SourceSignature != issued.Contract.SourceSignature || resumed.Contract.AllowedEvidence[0] != oldRef {
		t.Fatalf("unrelated sync changed frozen issued inputs: %+v %v", resumed, err)
	}
	if err := service.Submit(issued.ID, "historical-reference", safetyResult(t, *issued.Contract, "The start")); err != nil {
		t.Fatalf("historical issued citation rejected: %v", err)
	}
	plan, err := service.Plan(request)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Tasks) != 0 || len(plan.Outputs) != 1 || plan.Outputs[0].State != "fresh" {
		t.Fatalf("unchanged scoped output was not reused: %+v", plan)
	}
}

func TestServiceIssuedContractCannotWidenEvidenceToAnotherChapter(t *testing.T) {
	p, _ := inputProject(t)
	service := New(p)
	request := Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"}
	plan, err := service.Plan(request)
	if err != nil {
		t.Fatal(err)
	}
	c := plan.Tasks[0].Contract
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	_, refs, err := repo.EvidenceSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	foreign := refs[len(refs)-1]
	if foreign.ChapterID == c.ChapterID {
		t.Fatal("foreign-reference fixture is not foreign")
	}
	c.AllowedEvidence = []Citation{{ParagraphID: foreign.ParagraphID, ParagraphRevisionID: foreign.ParagraphRevisionID, SourceRevisionID: foreign.SourceRevisionID}}
	// Recreate an issued record from an imported/corrupt durable snapshot. The
	// public service must still bind allowed references to the declared scope.
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := json.Marshal(runScope{Request: request})
	if err != nil {
		t.Fatal(err)
	}
	run, _, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: "safety-foreign-window", Goal: c.Kind, ScopeJSON: string(scope), SourceSignature: plan.SourceSignature, PlanVersion: PlanVersion, Tasks: []manuscriptrepo.TaskDefinition{{Signature: hashParts(string(raw)), Instruction: Instruction(c), ContractJSON: string(raw)}}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := repo.NextTask(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Submit(task.ID, "foreign-window", safetyResult(t, c, "An unrelated chapter")); !errors.Is(err, ErrStaleInputs) {
		t.Fatalf("foreign issued evidence was not rejected: %v", err)
	}
}

func TestServiceCanonicalPrerequisitesSurvivePrettyEscapedJSONAndRestart(t *testing.T) {
	p, _ := inputProject(t)
	service := New(p)
	started, err := service.Start(Request{Goals: []string{"chapter-summary"}, ChapterID: "ch-0001"})
	if err != nil {
		t.Fatal(err)
	}
	scene := started.NextTask
	compact := safetyResult(t, *scene.Contract, "A <>& 猫")
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, compact, "", "  "); err != nil {
		t.Fatal(err)
	}
	pretty := formatted.String()
	for escaped, literal := range map[string]string{`\u003c`: "<", `\u003e`: ">", `\u0026`: "&", "猫": `\u732b`} {
		pretty = strings.ReplaceAll(pretty, escaped, literal)
	}
	if !strings.Contains(pretty, "\n  ") || !strings.Contains(pretty, "<>&") || !strings.Contains(pretty, `\u732b`) {
		t.Fatal("fixture lost pretty formatting, HTML characters, or escaped Unicode")
	}
	if err := service.Submit(scene.ID, "pretty-source", []byte(pretty)); err != nil {
		t.Fatalf("pretty scene submission: %v", err)
	}
	summary, err := New(p).Next(started.Run.ID)
	if err != nil || summary == nil || summary.Contract.Kind != "chapter-summary" {
		t.Fatalf("summary issuance: %+v %v", summary, err)
	}
	var value any
	if err := json.Unmarshal([]byte(pretty), &value); err != nil {
		t.Fatal(err)
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(canonical, []byte(pretty)) {
		t.Fatal("canonical fixture did not differ from original host bytes")
	}
	if len(summary.Contract.Dependencies) != 1 {
		t.Fatalf("dependencies: %+v", summary.Contract.Dependencies)
	}
	dependency := summary.Contract.Dependencies[0]
	_, payloadHash, err := candidate.HashPayload(canonical)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dependency.Payload, canonical) || dependency.PayloadHash != payloadHash {
		t.Fatalf("dependency did not retain deterministic semantic payload: %+v", dependency)
	}
	resumed, err := New(p).Next(started.Run.ID)
	if err != nil || resumed == nil || resumed.ID != summary.ID || resumed.Signature != summary.Signature || resumed.ContractJSON != summary.ContractJSON {
		t.Fatalf("restarted issued dependency changed: %+v %v", resumed, err)
	}
	if err := New(p).Submit(scene.ID, "pretty-source", canonical); !errors.Is(err, manuscriptrepo.ErrSignatureConflict) {
		t.Fatalf("semantically equivalent changed raw bytes did not conflict: %v", err)
	}
	if err := New(p).Submit(scene.ID, "pretty-source", []byte(pretty)); err != nil {
		t.Fatalf("exact original retry: %v", err)
	}
	if err := New(p).Submit(summary.ID, "summary", servicePayload(t, *resumed.Contract)); err != nil {
		t.Fatalf("summary with canonical prerequisite: %v", err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	stored, found, err := repo.TaskSubmission(scene.ID, "pretty-source")
	if err != nil || !found || stored != pretty {
		t.Fatalf("raw idempotency bytes changed: found=%v err=%v", found, err)
	}
}

func TestServiceRejectsChangedSelectionSignatureWithoutStalingUnrelatedTask(t *testing.T) {
	p, _ := inputProject(t)
	service := New(p)
	request := Request{Goals: []string{"chapter-summary"}, ChapterID: "ch-0001"}
	started, err := service.Start(request)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Submit(started.NextTask.ID, "prerequisite", safetyResult(t, *started.NextTask.Contract, "The start")); err != nil {
		t.Fatal(err)
	}
	summary, err := service.Next(started.Run.ID)
	if err != nil || summary == nil {
		t.Fatalf("summary: %+v %v", summary, err)
	}
	unrelated, err := service.Start(Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0002"})
	if err != nil {
		t.Fatal(err)
	}
	contract := *summary.Contract
	if len(contract.Dependencies) != 1 || contract.Dependencies[0].TaskID != started.NextTask.ID {
		t.Fatal("selection test lacks a valid bound prerequisite")
	}
	contract.SelectionSignature = "changed-selection-signature"
	raw, err := json.Marshal(contract)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := json.Marshal(runScope{Request: request})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	run, _, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: "safety-imported-selection", Goal: contract.Kind, ScopeJSON: string(scope), SourceSignature: started.Plan.SourceSignature, PlanVersion: PlanVersion, Tasks: []manuscriptrepo.TaskDefinition{{Signature: hashParts(string(raw)), Instruction: Instruction(contract), ContractJSON: string(raw)}}})
	if err != nil {
		repo.Close()
		t.Fatal(err)
	}
	issued, err := repo.NextTask(run.ID)
	repo.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Submit(issued.ID, "bad-selection", servicePayload(t, contract)); !errors.Is(err, ErrStaleInputs) {
		t.Fatalf("changed selection signature accepted: %v", err)
	}
	status, err := service.Status(run.ID)
	if err != nil || status.TaskCounts.Issued != 1 || status.TaskCounts.Completed != 0 {
		t.Fatalf("selection rejection changed issued state: %+v %v", status, err)
	}
	if err := service.Submit(unrelated.NextTask.ID, "unrelated", safetyResult(t, *unrelated.NextTask.Contract, "Elias waits")); err != nil {
		t.Fatalf("selection mismatch invalidated unrelated chapter: %v", err)
	}
}
