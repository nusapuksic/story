package analysis

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
)

func TestCandidateCanonicalEnvelopeCannotRedefineItsDurableIssuedTask(t *testing.T) {
	for _, change := range []string{"contract", "contract-version", "instruction-version", "provenance"} {
		t.Run(change, func(t *testing.T) {
			p, _ := inputProject(t)
			service := New(p)
			request := Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"}
			started := startServiceTask(t, service, request)
			task, contract := started.NextTask, *started.NextTask.Contract
			payload := safetyResult(t, contract, "An untrusted publication")
			if err := ValidateResult(contract, payload); err != nil {
				t.Fatal(err)
			}
			refs := []candidate.Citation{}
			var result struct {
				Citations []Citation `json:"citations"`
			}
			if err := json.Unmarshal(payload, &result); err != nil {
				t.Fatal(err)
			}
			for _, ref := range result.Citations {
				refs = append(refs, candidate.Citation{ParagraphID: ref.ParagraphID, ParagraphRevisionID: ref.ParagraphRevisionID, SourceRevisionID: ref.SourceRevisionID})
			}
			input := candidate.Input{LogicalKey: contract.LogicalKey, Kind: contract.Kind, ChapterID: contract.ChapterID, RunID: task.RunID, TaskID: task.ID, TaskSignature: task.Signature, SourceSignature: contract.SourceSignature, ContextSignature: contract.ContextSignature, SelectionSignature: contract.SelectionSignature, ContractVersion: contract.Version, InstructionVersion: contract.InstructionVersion, SubmissionKey: "publication-only", Submission: string(payload), Contract: json.RawMessage(task.ContractJSON), Payload: payload, Citations: refs}
			switch change {
			case "contract":
				// The altered contract is itself valid and still permits this
				// payload, but is not the one Story froze when issuing the task.
				contract.MaxSubmissionBytes--
				input.Contract, _ = json.Marshal(contract)
				if _, err := DecodeContract(string(input.Contract)); err != nil {
					t.Fatal(err)
				}
				if err := ValidateResult(contract, payload); err != nil {
					t.Fatal(err)
				}
			case "contract-version":
				input.ContractVersion = "host-supplied-other-version"
			case "instruction-version":
				input.InstructionVersion = "host-supplied-other-instruction"
			case "provenance":
				input.Provenance = json.RawMessage(`{"host":"invented-provenance"}`)
			}
			record, created, err := candidate.PublishLocked(p.Dir, input)
			if err != nil || !created {
				t.Fatalf("low-level valid envelope fixture: %#v %v %v", record, created, err)
			}
			if err := candidate.Validate(p.Dir); err != nil {
				t.Fatalf("fixture must pass journal structure checks: %v", err)
			}
			view, err := service.ShowCandidate(record.ID, 0)
			if err != nil || view.Freshness != "invalid" {
				t.Fatalf("Show accepted redefined task inputs: %+v %v", view, err)
			}
			if freshness, err := service.CandidateFreshness(record); err != nil || freshness != "invalid" {
				t.Fatalf("freshness accepted redefined task inputs: %s %v", freshness, err)
			}
			if plan, err := service.Plan(request); err == nil {
				for _, output := range plan.Outputs {
					if output.State == "fresh" || output.CandidateID == record.ID {
						t.Fatalf("plan reused an invalid publication: %+v", plan)
					}
				}
				if len(plan.Tasks) == 0 {
					t.Fatalf("plan silently accepted invalid publication: %+v", plan)
				}
			}
			// This takes the canonical-publication replay path before the
			// normal schema/freshness path, modeling a file/database crash.
			if err := New(p).Submit(task.ID, input.SubmissionKey, payload); err == nil {
				t.Fatal("replay completed a task using mismatched publication inputs")
			}
			repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
			if err != nil {
				t.Fatal(err)
			}
			defer repo.Close()
			status, err := repo.Status(started.Run.ID)
			if err != nil || status.TaskCounts.Issued != 1 || status.TaskCounts.Completed != 0 {
				t.Fatalf("invalid replay mutated task state: %+v %v", status, err)
			}
			if _, found, err := repo.TaskSubmission(task.ID, input.SubmissionKey); err != nil || found {
				t.Fatalf("invalid replay recorded submission: %v %v", found, err)
			}
		})
	}
}

func TestCompletedCandidateRequiresCanonicalJournalForPlanningAndExactRetry(t *testing.T) {
	p, _ := inputProject(t)
	service := New(p)
	request := Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"}
	started := startServiceTask(t, service, request)
	payload := safetyResult(t, *started.NextTask.Contract, "A published result")
	if err := service.Submit(started.NextTask.ID, "completed", payload); err != nil {
		t.Fatal(err)
	}
	if err := service.ValidatePublications(); err != nil {
		t.Fatalf("legitimate publication failed validation: %v", err)
	}
	if err := os.Remove(p.Path(candidate.Path)); err != nil {
		t.Fatal(err)
	}
	if _, err := New(p).Plan(request); err == nil {
		t.Fatal("planning accepted a completed modern task without its canonical publication")
	}
	if err := New(p).Submit(started.NextTask.ID, "completed", payload); err == nil {
		t.Fatal("exact retry silently accepted a lost canonical publication")
	}
	if err := New(p).ValidatePublications(); err == nil {
		t.Fatal("publication validation accepted a lost canonical journal")
	}
	if _, err := New(p).Start(request); err == nil {
		t.Fatal("start replaced missing canonical state with a new run")
	}
	if _, err := os.Stat(p.Path(candidate.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read/ retry reconstructed canonical artifacts from SQLite: %v", err)
	}
	db, err := sql.Open("sqlite", p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var runs, tasks, submissions int
	if err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM analysis_runs), (SELECT COUNT(*) FROM analysis_tasks), (SELECT COUNT(*) FROM task_submissions)`).Scan(&runs, &tasks, &submissions); err != nil {
		t.Fatal(err)
	}
	if runs != 1 || tasks != 1 || submissions != 1 {
		t.Fatalf("failed validation changed durable history: runs=%d tasks=%d submissions=%d", runs, tasks, submissions)
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM analysis_tasks WHERE id=?`, started.NextTask.ID).Scan(&status); err != nil || status != manuscriptrepo.RunStatusCompleted {
		t.Fatalf("failed validation rewrote task history: %s %v", status, err)
	}
}
