package analysis

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/candidatebinding"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/reviewlog"
)

func (s *Service) publish(repo *manuscriptrepo.Repository, task manuscriptrepo.Task, c Contract, key string, data []byte) (candidate.Record, bool, error) {
	var result struct {
		Citations []Citation      `json:"citations"`
		Executor  json.RawMessage `json:"executor"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return candidate.Record{}, false, err
	}
	refs := make([]candidate.Citation, 0, len(result.Citations))
	for _, ref := range result.Citations {
		refs = append(refs, candidate.Citation{ParagraphID: ref.ParagraphID, ParagraphRevisionID: ref.ParagraphRevisionID, SourceRevisionID: ref.SourceRevisionID})
	}
	return candidate.PublishLocked(s.Project.Dir, candidate.Input{LogicalKey: c.LogicalKey, Kind: c.Kind, ChapterID: c.ChapterID, RunID: task.RunID, TaskID: task.ID, TaskSignature: task.Signature, SourceSignature: c.SourceSignature, ContextSignature: c.ContextSignature, SelectionSignature: c.SelectionSignature, ContractVersion: c.Version, InstructionVersion: c.InstructionVersion, SubmissionKey: key, Submission: string(data), Contract: json.RawMessage(task.ContractJSON), Payload: data, Citations: refs, Provenance: result.Executor})
}

// The canonical journal is also the replay record for the file/database
// boundary. Replaying never republishes an artifact or rechecks current prose:
// the immutable candidate was validated before its atomic publication.
func (s *Service) replayRecord(repo *manuscriptrepo.Repository, record candidate.Record) error {
	task, err := repo.TaskByID(record.TaskID)
	if err != nil {
		return fmt.Errorf("candidate %s task: %w", record.ID, err)
	}
	if _, err := validateRecordTaskBinding(record, task); err != nil {
		return err
	}
	previous, found, err := repo.TaskSubmission(task.ID, record.SubmissionKey)
	if err != nil {
		return err
	}
	if found {
		if previous != record.Submission {
			return manuscriptrepo.ErrSignatureConflict
		}
		return nil
	}
	if task.Status != manuscriptrepo.RunStatusIssued {
		return fmt.Errorf("candidate %s cannot replay task from %s: %w", record.ID, task.Status, manuscriptrepo.ErrInvalidState)
	}
	return repo.Submit(task.ID, record.SubmissionKey, record.Submission)
}

func validateRecordTaskBinding(record candidate.Record, task manuscriptrepo.Task) (Contract, error) {
	return candidatebinding.Validate(record, task)
}
func (s *Service) replayPublications(repo *manuscriptrepo.Repository, runID string) error {
	records, err := candidate.Load(s.Project.Dir)
	if err != nil {
		return err
	}
	for _, record := range records {
		if runID != "" && record.RunID != runID {
			continue
		}
		task, err := repo.TaskByID(record.TaskID)
		if err != nil {
			return err
		}
		if task.Status == manuscriptrepo.RunStatusCompleted {
			continue
		}
		if err := s.replayRecord(repo, record); err != nil {
			return err
		}
	}
	return nil
}

func checkCompletedPublications(repo *manuscriptrepo.Repository, records []candidate.Record, results []manuscriptrepo.TaskResult) error {
	return candidatebinding.CheckCompleted(repo, records, results)
}

// ValidatePublications verifies historical bindings without changing task state
// or treating old-source candidates as current manuscript truth.
func (s *Service) ValidatePublications() error {
	repo, err := s.readRepository()
	if err != nil {
		return err
	}
	defer repo.Close()
	return candidatebinding.ValidateRepository(s.Project.Dir, repo)
}
func (r *resultResolver) selectedCandidate(work Work) (*selectedResult, error) {
	if result, ok := r.cache[work.LogicalKey]; ok {
		return result, nil
	}
	if r.visiting[work.LogicalKey] {
		return nil, errors.New("invalid cyclic candidate prerequisite")
	}
	r.visiting[work.LogicalKey] = true
	defer delete(r.visiting, work.LogicalKey)
	source, refs, synced, err := r.inputs.workInputs(work)
	if err != nil {
		return nil, err
	}
	if !synced {
		r.cache[work.LogicalKey] = nil
		return nil, nil
	}
	deps := []Dependency{}
	for _, key := range work.Dependencies {
		dependencyWork, err := r.work(key)
		if err != nil {
			return nil, err
		}
		selected, err := r.selectedCandidate(dependencyWork)
		if err != nil {
			return nil, err
		}
		if selected == nil {
			r.cache[work.LogicalKey] = nil
			return nil, nil
		}
		deps = append(deps, selected.dependency())
	}
	valid := map[string]*selectedResult{}
	ids := []string{}
	for _, record := range r.records {
		if record.LogicalKey != work.LogicalKey || record.Kind != work.Kind || record.ChapterID != work.ChapterID || record.SourceSignature != source || record.ContextSignature != r.contextSignature {
			continue
		}
		c, err := DecodeContract(string(record.Contract))
		if err != nil {
			continue
		}
		task, err := r.repo.TaskByID(record.TaskID)
		if err != nil {
			return nil, err
		}
		bound, err := validateRecordTaskBinding(record, task)
		if err != nil {
			return nil, err
		}
		c = bound
		status, err := r.repo.Status(task.RunID)
		if err != nil {
			return nil, err
		}
		expected := deps
		if status.Run.PlanVersion == LegacyContractPlanVersion {
			expected = legacyDependencies(deps)
		}
		if c.LogicalKey != record.LogicalKey || c.SourceSignature != source || c.ContextSignature != r.contextSignature || c.SelectionSignature != selectionSignature(expected) || !dependenciesEqual(c.Dependencies, expected) || !sameEvidenceWindow(c.AllowedEvidence, refs) {
			continue
		}
		if task.Signature != record.TaskSignature || task.RunID != record.RunID {
			return nil, errors.New("candidate task binding is invalid")
		}
		if err := ValidateResult(c, record.Payload); err != nil {
			continue
		}
		if err := r.resolveEvidence(c); err != nil {
			continue
		}
		review, err := reviewlog.Resolve(r.reviewEvents, "candidate:"+record.ID, strings.TrimPrefix(record.PayloadHash, "sha256:"))
		if err != nil {
			return nil, err
		}
		if review.Status != "accepted" && review.Status != "unreviewed" {
			continue
		}
		copy := record
		result := &selectedResult{task: task, contract: c, payload: string(record.Payload), record: &copy, selectionRevision: r.epochs[work.LogicalKey]}
		valid[record.ID] = result
		ids = append(ids, record.ID)
	}
	// A running refresh may consume its own alternatives while the selection
	// revision remains the one it started with. A later explicit selection
	// takes precedence, and exact candidate identities invalidate dependents.
	if r.preferredRun != "" && r.epochs[work.LogicalKey] == r.startEpochs[work.LogicalKey] {
		for _, id := range ids {
			if result := valid[id]; result.task.RunID == r.preferredRun {
				r.cache[work.LogicalKey] = result
				return result, nil
			}
		}
	}
	effective, _, found, err := candidate.EffectiveState(r.records, r.selections, work.LogicalKey)
	if err != nil {
		return nil, err
	}
	if found {
		if selected := valid[effective.ID]; selected != nil {
			r.cache[work.LogicalKey] = selected
			return selected, nil
		}
	}
	if len(ids) > 0 {
		return nil, &selectionError{Requirement: SelectionRequirement{LogicalKey: work.LogicalKey, CandidateIDs: ids, Reason: "effective candidate is stale; explicitly select a fresh alternative"}}
	}
	if found {
		review, err := reviewlog.Resolve(r.reviewEvents, "candidate:"+effective.ID, strings.TrimPrefix(effective.PayloadHash, "sha256:"))
		if err != nil {
			return nil, err
		}
		if review.Status != "accepted" && review.Status != "unreviewed" {
			return nil, &selectionError{Requirement: SelectionRequirement{LogicalKey: work.LogicalKey, CandidateIDs: ids, Reason: "effective candidate review is " + review.Status + "; select another candidate, undo the decision, or request --force"}}
		}
	}
	r.cache[work.LogicalKey] = nil
	return nil, nil
}

func legacyDependencies(deps []Dependency) []Dependency {
	result := make([]Dependency, len(deps))
	copy(result, deps)
	for i := range result {
		result[i].CandidateID = ""
		result[i].SelectionRevision = ""
		result[i].PayloadHash = hashParts(string(result[i].Payload))
	}
	return result
}
