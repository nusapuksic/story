package analysis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
)

var (
	ErrStalePlan           = errors.New("stale_plan")
	ErrOperationIncomplete = errors.New("operation_incomplete")
)

// PendingPublicationsError identifies the runs that need to resume publication.
type PendingPublicationsError struct {
	RunIDs []string
}

func (e *PendingPublicationsError) Error() string {
	return "operation_incomplete: resume the affected runs before requesting a new plan"
}

func (e *PendingPublicationsError) Unwrap() error { return ErrOperationIncomplete }

// Preview prepares a read-only plan signature that also binds the original
// request, including force intent.
func (s *Service) Preview(ctx context.Context, request Request) (Plan, string, error) {
	if err := ctx.Err(); err != nil {
		return Plan{}, "", err
	}
	repo, err := s.readRepository()
	if err != nil {
		return Plan{}, "", err
	}
	defer repo.Close()
	return s.boundPlan(ctx, repo, request)
}

// StartBound recomputes an approved preview under the mutation lock. The
// optional checkEvidence callback validates whether exact planned paragraphs
// can be served by the caller and must not mutate Story state.
func (s *Service) StartBound(ctx context.Context, request Request, expectedPlanSignature string, checkEvidence func(manuscriptrepo.ParagraphReference) error) (StartResult, error) {
	if strings.TrimSpace(expectedPlanSignature) == "" {
		return StartResult{}, fmt.Errorf("%w: a compile preview signature is required", ErrStalePlan)
	}
	unlock, err := reviewlog.LockProjectContext(ctx, s.Project.Dir)
	if err != nil {
		return StartResult{}, err
	}
	defer unlock()
	p, err := project.OpenInspect(s.Project.Dir)
	if err != nil {
		return StartResult{}, err
	}
	if p.Config.ProjectID != s.Project.Config.ProjectID {
		return StartResult{}, fmt.Errorf("%w: project identity changed", ErrStalePlan)
	}
	current := New(p)
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		return StartResult{}, err
	}
	defer repo.Close()
	plan, signature, err := current.boundPlan(ctx, repo, request)
	if err != nil {
		if errors.Is(err, ErrNotSynchronized) || errors.Is(err, ErrEvidenceBudget) || errors.Is(err, errPlanScopeUnavailable) {
			return StartResult{}, fmt.Errorf("%w: %w", ErrStalePlan, err)
		}
		return StartResult{}, err
	}
	if signature != expectedPlanSignature {
		return StartResult{}, fmt.Errorf("%w: request or inputs changed since preview", ErrStalePlan)
	}
	if checkEvidence != nil {
		for _, task := range plan.Tasks {
			if err := readContractEvidence(ctx, repo, task.Contract, checkEvidence); err != nil {
				return StartResult{}, err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return StartResult{}, err
	}
	return current.startPlan(repo, request, plan)
}

func (s *Service) boundPlan(ctx context.Context, repo *manuscriptrepo.Repository, request Request) (Plan, string, error) {
	if err := s.checkPendingPublications(ctx, repo); err != nil {
		return Plan{}, "", err
	}
	plan, err := s.plan(repo, request)
	if err != nil {
		return Plan{}, "", err
	}
	if err := ctx.Err(); err != nil {
		return Plan{}, "", err
	}
	data, err := json.Marshal(struct {
		Request Request
		Plan    Plan
	}{Request: request, Plan: plan})
	if err != nil {
		return Plan{}, "", err
	}
	return plan, hashParts("story-compile-preview-v1", string(data)), nil
}

func (s *Service) checkPendingPublications(ctx context.Context, repo *manuscriptrepo.Repository) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	records, err := candidate.Load(s.Project.Dir)
	if err != nil {
		return err
	}
	pending := map[string]bool{}
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return err
		}
		task, err := repo.TaskByID(record.TaskID)
		if err != nil {
			return fmt.Errorf("candidate %s task: %w", record.ID, err)
		}
		if task.Status != manuscriptrepo.RunStatusCompleted {
			pending[task.RunID] = true
		}
	}
	if len(pending) == 0 {
		return ctx.Err()
	}
	runIDs := make([]string, 0, len(pending))
	for id := range pending {
		runIDs = append(runIDs, id)
	}
	slices.Sort(runIDs)
	return &PendingPublicationsError{RunIDs: runIDs}
}

type IssuedTask struct {
	TaskID      string                              `json:"task_id"`
	RunID       string                              `json:"run_id"`
	Signature   string                              `json:"signature"`
	Status      string                              `json:"status"`
	Instruction string                              `json:"instruction"`
	Contract    Contract                            `json:"contract"`
	Evidence    []manuscriptrepo.ParagraphReference `json:"evidence"`
}

// ReadIssuedTask returns the frozen contract and exact historical paragraphs.
// It works after subsequent manuscript edits or task completion.
func (s *Service) ReadIssuedTask(ctx context.Context, taskID string) (IssuedTask, error) {
	if err := ctx.Err(); err != nil {
		return IssuedTask{}, err
	}
	repo, err := s.readRepository()
	if err != nil {
		return IssuedTask{}, err
	}
	defer repo.Close()
	task, err := repo.IssuedTaskByID(ctx, taskID)
	if err != nil {
		return IssuedTask{}, err
	}
	contract, err := DecodeContract(task.ContractJSON)
	if err != nil {
		return IssuedTask{}, err
	}
	result := IssuedTask{TaskID: task.ID, RunID: task.RunID, Signature: task.Signature, Status: task.Status,
		Instruction: task.Instruction, Contract: contract, Evidence: make([]manuscriptrepo.ParagraphReference, 0, len(contract.AllowedEvidence))}
	if err := readContractEvidence(ctx, repo, contract, func(ref manuscriptrepo.ParagraphReference) error {
		result.Evidence = append(result.Evidence, ref)
		return nil
	}); err != nil {
		return IssuedTask{}, err
	}
	return result, nil
}

func readContractEvidence(ctx context.Context, repo *manuscriptrepo.Repository, contract Contract, visit func(manuscriptrepo.ParagraphReference) error) error {
	for _, ref := range contract.AllowedEvidence {
		if err := ctx.Err(); err != nil {
			return err
		}
		paragraph, err := repo.ResolveParagraphRevision(ref.ParagraphID, ref.ParagraphRevisionID, ref.SourceRevisionID)
		if err != nil {
			return fmt.Errorf("resolve issued evidence for paragraph %s: %w", ref.ParagraphID, err)
		}
		if err := visit(paragraph); err != nil {
			return err
		}
	}
	return ctx.Err()
}
