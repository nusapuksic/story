// Package candidatebinding validates canonical analysis artifacts against the
// durable task inputs, without consulting current prose or invoking inference.
package candidatebinding

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/taskcontract"
)

const CandidatePlanVersion = "story-plan-v2"

// Validate checks the immutable publication/task identity, complete contract,
// version and provenance binding. Freshness belongs to the analysis service.
func Validate(record candidate.Record, task manuscriptrepo.Task) (taskcontract.Contract, error) {
	if task.Status != manuscriptrepo.RunStatusIssued && task.Status != manuscriptrepo.RunStatusCompleted {
		return taskcontract.Contract{}, errors.New("candidate task was not issued or completed")
	}
	if task.ID != record.TaskID || task.RunID != record.RunID || task.Signature != record.TaskSignature {
		return taskcontract.Contract{}, errors.New("candidate task identity or signature conflicts")
	}
	contract, err := taskcontract.DecodeContract(task.ContractJSON)
	if err != nil {
		return taskcontract.Contract{}, err
	}
	storedHash, err := canonicalHash(record.Contract)
	if err != nil {
		return taskcontract.Contract{}, err
	}
	taskHash, err := canonicalHash(json.RawMessage(task.ContractJSON))
	if err != nil {
		return taskcontract.Contract{}, err
	}
	if storedHash != taskHash || contract.Kind != record.Kind || contract.ChapterID != record.ChapterID || contract.LogicalKey != record.LogicalKey || contract.SourceSignature != record.SourceSignature || contract.ContextSignature != record.ContextSignature || contract.SelectionSignature != record.SelectionSignature || contract.Version != record.ContractVersion || contract.InstructionVersion != record.InstructionVersion {
		return taskcontract.Contract{}, errors.New("candidate publication inputs do not match the immutable task")
	}
	if err := taskcontract.ValidateResult(contract, []byte(record.Submission)); err != nil {
		return taskcontract.Contract{}, err
	}
	canonical, payloadHash, err := candidate.HashPayload(json.RawMessage(record.Submission))
	if err != nil {
		return taskcontract.Contract{}, err
	}
	if !bytes.Equal(canonical, record.Payload) || payloadHash != record.PayloadHash {
		return taskcontract.Contract{}, errors.New("candidate payload differs from original host submission")
	}
	var result struct {
		Executor json.RawMessage `json:"executor"`
	}
	if err := json.Unmarshal(record.Payload, &result); err != nil {
		return taskcontract.Contract{}, err
	}
	if len(result.Executor) != 0 || len(record.Provenance) != 0 {
		left, err := canonicalHash(result.Executor)
		if err != nil {
			return taskcontract.Contract{}, err
		}
		right, err := canonicalHash(record.Provenance)
		if err != nil {
			return taskcontract.Contract{}, err
		}
		if left != right {
			return taskcontract.Contract{}, errors.New("candidate provenance differs from original host provenance")
		}
	}
	return contract, nil
}

func canonicalHash(raw json.RawMessage) ([sha256.Size]byte, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return [sha256.Size]byte{}, err
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	return sha256.Sum256(canonical), nil
}

// CheckCompleted prevents a completed modern task's SQLite projection from
// replacing a missing canonical artifact. Historical pre-publication tasks
// retain their original inspectable meaning without invented candidates.
func CheckCompleted(repo *manuscriptrepo.Repository, records []candidate.Record, results []manuscriptrepo.TaskResult) error {
	byTask := map[string]candidate.Record{}
	for _, record := range records {
		byTask[record.TaskID] = record
	}
	versions := map[string]string{}
	for _, result := range results {
		version, known := versions[result.Task.RunID]
		if !known {
			status, err := repo.Status(result.Task.RunID)
			if err != nil {
				return err
			}
			version = status.Run.PlanVersion
			versions[result.Task.RunID] = version
		}
		if version != CandidatePlanVersion {
			continue
		}
		record, found := byTask[result.Task.ID]
		if !found || record.SubmissionKey != result.SubmissionSignature || record.Submission != result.PayloadJSON {
			return fmt.Errorf("completed task %s has no matching canonical candidate; restore the canonical model journal from a verified backup", result.Task.ID)
		}
	}
	return nil
}

// ValidateRepository checks a snapshot's journals, frozen task contracts,
// historical manuscript citations and exact completed-submission bindings.
// artifactDir may be an export while repo is its hydrated temporary database.
func ValidateRepository(artifactDir string, repo *manuscriptrepo.Repository) error {
	if err := candidate.Validate(artifactDir); err != nil {
		return err
	}
	records, err := candidate.Load(artifactDir)
	if err != nil {
		return err
	}
	for _, record := range records {
		task, err := repo.TaskByID(record.TaskID)
		if err != nil {
			return err
		}
		contract, err := Validate(record, task)
		if err != nil {
			return err
		}
		for _, ref := range contract.AllowedEvidence {
			if _, err := repo.ResolveParagraphRevision(ref.ParagraphID, ref.ParagraphRevisionID, ref.SourceRevisionID); err != nil {
				return fmt.Errorf("candidate %s historical evidence: %w", record.ID, err)
			}
		}
		if task.Status == manuscriptrepo.RunStatusCompleted {
			payload, found, err := repo.TaskSubmission(task.ID, record.SubmissionKey)
			if err != nil {
				return err
			}
			if !found || payload != record.Submission {
				return fmt.Errorf("candidate %s has inconsistent completed task state", record.ID)
			}
		}
	}
	results, err := repo.CompletedTaskResults()
	if err != nil {
		return err
	}
	return CheckCompleted(repo, records, results)
}
