package analysis

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/candidatebinding"
	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/recovery"
	"github.com/nusapuksic/story/internal/reviewlog"
)

const PlanVersion = candidatebinding.CandidatePlanVersion
const LegacyContractPlanVersion = "story-plan-v1"

var (
	ErrStaleInputs         = errors.New("stale_task_inputs")
	ErrStaleContext        = errors.New("stale task author-context signature")
	ErrScopeExpansion      = errors.New("required_scope_expansion")
	ErrNotSynchronized     = errors.New("unsynchronized_manuscript: synchronize the selected scope before planning")
	ErrMissingPrerequisite = errors.New("missing_task_prerequisite")
	ErrEvidenceBudget      = errors.New("task_evidence_budget_exceeded")
	ErrSelectionRequired   = errors.New("selection_required")
	ErrInvalidSubmission   = errors.New("invalid_submission")
)

// Service is the single provider-free lifecycle used by CLI and future MCP
// adapters. Project locks cover signature validation and durable mutations.
type Service struct {
	Project          *project.Project
	afterPublication func(candidate.Record) error
}

func New(p *project.Project) *Service { return &Service{Project: p} }

type TaskView struct {
	manuscriptrepo.Task
	Contract *Contract `json:"contract,omitempty"`
}

type StartResult struct {
	Run      manuscriptrepo.Run `json:"run"`
	Created  bool               `json:"created"`
	NextTask *TaskView          `json:"next_task"`
	Plan     Plan               `json:"plan"`
}

type TaskState struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	LogicalKey string `json:"logical_key"`
	Status     string `json:"status"`
	Freshness  string `json:"freshness"`
	Reason     string `json:"reason,omitempty"`
}

type RunStatus struct {
	manuscriptrepo.Status
	Tasks []TaskState `json:"tasks"`
}

func (s *Service) repository() (*manuscriptrepo.Repository, error) {
	if err := project.ValidatePaths(s.Project.Dir); err != nil {
		return nil, err
	}
	if err := recovery.Check(s.Project.Dir); err != nil {
		return nil, err
	}
	return manuscriptrepo.Open(s.Project.Path(project.StoryDBPath))
}

func (s *Service) readRepository() (*manuscriptrepo.Repository, error) {
	if err := project.ValidatePaths(s.Project.Dir); err != nil {
		return nil, err
	}
	return manuscriptrepo.OpenReadOnly(s.Project.Path(project.StoryDBPath))
}

func (s *Service) Plan(request Request) (Plan, error) {
	repo, err := s.readRepository()
	if err != nil {
		return Plan{}, err
	}
	defer repo.Close()
	return s.plan(repo, request)
}

func (s *Service) Start(request Request) (StartResult, error) {
	unlock, err := reviewlog.LockProject(s.Project.Dir)
	if err != nil {
		return StartResult{}, err
	}
	defer unlock()
	repo, err := s.repository()
	if err != nil {
		return StartResult{}, err
	}
	defer repo.Close()
	if err := s.replayPublications(repo, ""); err != nil {
		return StartResult{}, err
	}
	plan, err := s.plan(repo, request)
	if err != nil {
		return StartResult{}, err
	}
	return s.startPlan(repo, request, plan)
}

func (s *Service) startPlan(repo *manuscriptrepo.Repository, request Request, plan Plan) (StartResult, error) {
	if plan.RequiredScopeExpansion != nil {
		return StartResult{Plan: plan}, fmt.Errorf("%w: %s", ErrScopeExpansion, plan.RequiredScopeExpansion.Reason)
	}
	if len(plan.SelectionRequired) > 0 {
		return StartResult{Plan: plan}, ErrSelectionRequired
	}
	request.Goals = append([]string(nil), plan.Goals...)
	scope, err := json.Marshal(runScope{Request: request, ContextSignature: plan.ContextSignature, SelectionRevisions: plan.SelectionRevisions})
	if err != nil {
		return StartResult{}, err
	}
	definitions := make([]manuscriptrepo.TaskDefinition, 0, len(plan.Tasks))
	for _, task := range plan.Tasks {
		raw, err := json.Marshal(task.Contract)
		if err != nil {
			return StartResult{}, err
		}
		definitions = append(definitions, manuscriptrepo.TaskDefinition{Signature: task.Signature, Instruction: task.Instruction, ContractJSON: string(raw)})
	}
	key := plan.RequestSignature
	if request.Force {
		key = hashParts(key, "force", ids.NewULID())
	}
	run, created, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: key, Goal: strings.Join(plan.Goals, ","), ScopeJSON: string(scope), SourceSignature: plan.SourceSignature, PlanVersion: PlanVersion, Tasks: definitions})
	if err != nil {
		return StartResult{}, err
	}
	task, err := s.next(repo, run.ID)
	if err != nil {
		return StartResult{}, err
	}
	status, err := repo.Status(run.ID)
	if err != nil {
		return StartResult{}, err
	}
	run = status.Run
	return StartResult{Run: run, Created: created, NextTask: task, Plan: plan}, nil
}

func (s *Service) Next(runID string) (*TaskView, error) {
	return s.NextContext(context.Background(), runID)
}

// NextContext allows cancellation before issuing or replaying a task.
func (s *Service) NextContext(ctx context.Context, runID string) (*TaskView, error) {
	unlock, err := reviewlog.LockProjectContext(ctx, s.Project.Dir)
	if err != nil {
		return nil, err
	}
	defer unlock()
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	defer repo.Close()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.next(repo, runID)
}

func (s *Service) next(repo *manuscriptrepo.Repository, runID string) (*TaskView, error) {
	if err := s.replayPublications(repo, runID); err != nil {
		return nil, err
	}
	status, err := repo.Status(runID)
	if err != nil {
		return nil, err
	}
	if status.Run.Status == manuscriptrepo.RunStatusCompleted || status.Run.Status == manuscriptrepo.RunStatusCancelled {
		return nil, nil
	}
	if status.Run.PlanVersion == manuscriptrepo.LegacyPlanVersion {
		if err := s.validateLegacyContext(status.Run); err != nil {
			return nil, err
		}
		task, err := repo.NextTask(runID)
		if err != nil || task == nil {
			return nil, err
		}
		return &TaskView{Task: *task}, nil
	}
	if status.Run.PlanVersion != PlanVersion && status.Run.PlanVersion != LegacyContractPlanVersion {
		return nil, fmt.Errorf("unsupported analysis plan %q", status.Run.PlanVersion)
	}
	tasks, err := repo.Tasks(runID)
	if err != nil {
		return nil, err
	}
	var next *manuscriptrepo.Task
	for i := range tasks {
		if tasks[i].Status == manuscriptrepo.RunStatusIssued {
			next = &tasks[i]
			break
		}
	}
	if next == nil {
		for i := range tasks {
			if tasks[i].Status == manuscriptrepo.RunStatusReady {
				next = &tasks[i]
				break
			}
		}
	}
	if next == nil {
		return nil, fmt.Errorf("%w: unfinished run has no available task", manuscriptrepo.ErrInvalidState)
	}
	c, err := DecodeContract(next.ContractJSON)
	if err != nil {
		return nil, err
	}
	resolver, err := s.resolverMode(repo, runID, c.ContextSignature, status.Run.PlanVersion == PlanVersion)
	if err != nil {
		return nil, err
	}
	c, err = resolver.validateTask(c, next.Status == manuscriptrepo.RunStatusReady)
	if err != nil {
		return nil, err
	}
	if next.Status == manuscriptrepo.RunStatusReady {
		raw, err := json.Marshal(c)
		if err != nil {
			return nil, err
		}
		instruction := Instruction(c)
		if err := repo.PrepareTask(next.ID, next.Signature, hashParts(string(raw), instruction), instruction, string(raw)); err != nil {
			return nil, err
		}
	}
	issued, err := repo.NextTask(runID)
	if err != nil || issued == nil {
		return nil, err
	}
	issued.SourceSignature = c.SourceSignature
	return &TaskView{Task: *issued, Contract: &c}, nil
}

// Submit preserves exact retries before freshness checks. A key reused with
// different bytes is a conflict even after source/context inputs change.
func (s *Service) Submit(taskID, key string, data []byte) error {
	return s.SubmitContext(context.Background(), taskID, key, data)
}

// SubmitContext observes cancellation before replay or publication. Once a
// candidate is published, the normal durable completion boundary applies.
func (s *Service) SubmitContext(ctx context.Context, taskID, key string, data []byte) error {
	if len(data) > MaxSubmissionBytes {
		return fmt.Errorf("%w: submission exceeds %d bytes", ErrInvalidSubmission, MaxSubmissionBytes)
	}
	if strings.TrimSpace(key) == "" {
		key = hashParts(taskID, string(data))
	}
	if len(key) > 256 {
		return fmt.Errorf("%w: submission idempotency key exceeds 256 bytes", ErrInvalidSubmission)
	}
	unlock, err := reviewlog.LockProjectContext(ctx, s.Project.Dir)
	if err != nil {
		return err
	}
	defer unlock()
	repo, err := s.repository()
	if err != nil {
		return err
	}
	defer repo.Close()
	previous, found, err := repo.TaskSubmission(taskID, key)
	if err != nil {
		return err
	}
	if found {
		if previous != string(data) {
			return manuscriptrepo.ErrSignatureConflict
		}
		task, err := repo.TaskByID(taskID)
		if err != nil {
			return err
		}
		status, err := repo.Status(task.RunID)
		if err != nil {
			return err
		}
		if status.Run.PlanVersion == PlanVersion {
			record, found, err := candidate.FindSubmission(s.Project.Dir, taskID, key)
			if err != nil {
				return err
			}
			if !found {
				return errors.New("completed task has no canonical candidate; restore the canonical model journal from a verified backup")
			}
			if _, err := validateRecordTaskBinding(record, task); err != nil {
				return err
			}
		}
		return nil
	}
	if record, found, err := candidate.FindSubmission(s.Project.Dir, taskID, key); err != nil {
		return err
	} else if found {
		if record.Submission != string(data) {
			return manuscriptrepo.ErrSignatureConflict
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return s.replayRecord(repo, record)
	}
	task, err := repo.TaskByID(taskID)
	if err != nil {
		return err
	}
	if task.Status != manuscriptrepo.RunStatusIssued {
		return fmt.Errorf("submit task from %s: %w", task.Status, manuscriptrepo.ErrInvalidState)
	}
	status, err := repo.Status(task.RunID)
	if err != nil {
		return err
	}
	if status.Run.PlanVersion == manuscriptrepo.LegacyPlanVersion {
		if err := s.validateLegacyContext(status.Run); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return repo.Submit(taskID, key, string(data))
	}
	if status.Run.PlanVersion != PlanVersion && status.Run.PlanVersion != LegacyContractPlanVersion {
		return fmt.Errorf("unsupported analysis plan %q", status.Run.PlanVersion)
	}
	c, err := DecodeContract(task.ContractJSON)
	if err != nil {
		return err
	}
	resolver, err := s.resolverMode(repo, task.RunID, c.ContextSignature, status.Run.PlanVersion == PlanVersion)
	if err != nil {
		return err
	}
	if _, err := resolver.validateTask(c, false); err != nil {
		return err
	}
	if err := ValidateResult(c, data); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSubmission, err)
	}
	// Manual Markdown edits do not participate in the mutation lock. Recheck
	// after validating the untrusted payload before committing task state.
	latest, err := s.resolverMode(repo, task.RunID, c.ContextSignature, status.Run.PlanVersion == PlanVersion)
	if err != nil {
		return err
	}
	if _, err := latest.validateTask(c, false); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	record, _, err := s.publish(repo, task, c, key, data)
	if err != nil {
		return err
	}
	if s.afterPublication != nil {
		if err := s.afterPublication(record); err != nil {
			return err
		}
	}
	return s.replayRecord(repo, record)
}

func (s *Service) Status(runID string) (RunStatus, error) {
	repo, err := s.readRepository()
	if err != nil {
		return RunStatus{}, err
	}
	defer repo.Close()
	status, err := repo.Status(runID)
	if err != nil {
		return RunStatus{}, err
	}
	tasks, err := repo.Tasks(runID)
	if err != nil {
		return RunStatus{}, err
	}
	result := RunStatus{Status: status, Tasks: []TaskState{}}
	for _, task := range tasks {
		state := TaskState{ID: task.ID, Status: task.Status, Freshness: "legacy_unbound"}
		if task.ContractJSON != "" {
			c, err := DecodeContract(task.ContractJSON)
			if err != nil {
				state.Freshness = "invalid"
				state.Reason = err.Error()
			} else {
				state.Kind, state.LogicalKey = c.Kind, c.LogicalKey
				resolver, err := s.resolverMode(repo, runID, c.ContextSignature, status.Run.PlanVersion == PlanVersion)
				if err == nil {
					_, err = resolver.validateTask(c, task.Status == manuscriptrepo.RunStatusReady)
				}
				state.Freshness = "fresh"
				if errors.Is(err, ErrMissingPrerequisite) {
					state.Freshness = "pending_prerequisites"
				} else if err != nil {
					state.Freshness = "stale"
				}
				if err != nil {
					state.Reason = err.Error()
				}
			}
		}
		result.Tasks = append(result.Tasks, state)
	}
	return result, nil
}

func (s *Service) Cancel(runID string) error {
	unlock, err := reviewlog.LockProject(s.Project.Dir)
	if err != nil {
		return err
	}
	defer unlock()
	repo, err := s.repository()
	if err != nil {
		return err
	}
	defer repo.Close()
	if err := s.replayPublications(repo, runID); err != nil {
		return err
	}
	return repo.Cancel(runID)
}

type runScope struct {
	Request            Request           `json:"request"`
	ContextSignature   string            `json:"context_signature,omitempty"`
	SelectionRevisions map[string]string `json:"selection_revisions,omitempty"`
}

func (s *Service) validateLegacyContext(run manuscriptrepo.Run) error {
	var scope runScope
	if err := json.Unmarshal([]byte(run.ScopeJSON), &scope); err != nil {
		return err
	}
	if scope.ContextSignature == "" {
		return nil
	}
	current, err := authorcontext.Signature(s.Project.Dir)
	if err != nil {
		return err
	}
	if current != scope.ContextSignature {
		return fmt.Errorf("%w: re-plan with current author context", ErrStaleContext)
	}
	return nil
}

// ValidateContext is read-only and retains inspection semantics for migrated
// generic runs that consumed an explicit author-context signature.
func (s *Service) ValidateContext(runID string) error {
	repo, err := s.readRepository()
	if err != nil {
		return err
	}
	defer repo.Close()
	status, err := repo.Status(runID)
	if err != nil {
		return err
	}
	if status.Run.Status == manuscriptrepo.RunStatusCompleted || status.Run.Status == manuscriptrepo.RunStatusCancelled {
		return nil
	}
	return s.validateLegacyContext(status.Run)
}

func hashParts(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
