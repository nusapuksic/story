package candidatebinding

import (
	"encoding/json"
	"testing"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/taskcontract"
)

func TestPublicationCanOnlyBindIssuedOrCompletedTask(t *testing.T) {
	c, err := taskcontract.NewContract("chapter-summary", "chapter-summary:ch-0001", "ch-0001", "source", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	contract, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	submission := `{"version":"story-task-result-v1","kind":"chapter-summary","outcome":"insufficient_evidence","citations":[],"payload":{"summary":"","claims":[]}}`
	payload, hash, err := candidate.HashPayload(json.RawMessage(submission))
	if err != nil {
		t.Fatal(err)
	}
	task := manuscriptrepo.Task{ID: "task-one", RunID: "run-one", Signature: "task-signature", ContractJSON: string(contract)}
	record := candidate.Record{LogicalKey: c.LogicalKey, Kind: c.Kind, ChapterID: c.ChapterID, TaskID: task.ID, RunID: task.RunID, TaskSignature: task.Signature, SourceSignature: c.SourceSignature, ContractVersion: c.Version, InstructionVersion: c.InstructionVersion, Contract: contract, Submission: submission, Payload: payload, PayloadHash: hash}
	for _, status := range []string{manuscriptrepo.RunStatusIssued, manuscriptrepo.RunStatusCompleted} {
		task.Status = status
		if _, err := Validate(record, task); err != nil {
			t.Fatalf("valid %s task: %v", status, err)
		}
	}
	for _, status := range []string{manuscriptrepo.RunStatusReady, manuscriptrepo.RunStatusCancelled, ""} {
		task.Status = status
		if _, err := Validate(record, task); err == nil {
			t.Fatalf("publication bound %q task", status)
		}
	}
}
