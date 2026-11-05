package analysis

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/retrieval"
	"github.com/nusapuksic/story/internal/reviewlog"
)

type OutputDecision struct {
	Work
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"`
	TaskID      string `json:"task_id,omitempty"`
	CandidateID string `json:"candidate_id,omitempty"`
}

type SelectionRequirement struct {
	LogicalKey   string   `json:"logical_key"`
	CandidateIDs []string `json:"candidate_ids"`
	Reason       string   `json:"reason"`
}
type selectionError struct{ Requirement SelectionRequirement }

func (e *selectionError) Error() string {
	return ErrSelectionRequired.Error() + ": " + e.Requirement.LogicalKey
}
func (e *selectionError) Unwrap() error { return ErrSelectionRequired }

type PlannedTask struct {
	Work
	Signature   string   `json:"signature"`
	Instruction string   `json:"instruction"`
	Contract    Contract `json:"contract"`
}

type Plan struct {
	Version                string                 `json:"version"`
	ProjectID              string                 `json:"project_id"`
	Goals                  []string               `json:"goals"`
	RequestedChapterScope  []string               `json:"requested_chapter_scope"`
	SearchedChapterScope   []string               `json:"searched_chapter_scope"`
	RequiredScopeExpansion *Expansion             `json:"required_scope_expansion"`
	SourceSignature        string                 `json:"source_signature"`
	ContextSignature       string                 `json:"context_signature,omitempty"`
	RequestSignature       string                 `json:"request_signature"`
	Outputs                []OutputDecision       `json:"outputs"`
	Tasks                  []PlannedTask          `json:"tasks"`
	Mutating               bool                   `json:"mutating"`
	SelectionRequired      []SelectionRequirement `json:"selection_required"`
	SelectionRevisions     map[string]string      `json:"selection_revisions,omitempty"`
}

func (s *Service) plan(repo *manuscriptrepo.Repository, request Request) (Plan, error) {
	contextSignature := ""
	var err error
	if request.AuthorContext {
		contextSignature, err = authorcontext.Signature(s.Project.Dir)
		if err != nil {
			return Plan{}, err
		}
	}
	resolver, err := s.resolver(repo, "", contextSignature)
	if err != nil {
		return Plan{}, err
	}
	closure, err := BuildClosure(request, resolver.inputs.ChapterIDs)
	if err != nil {
		return Plan{}, err
	}
	plan := Plan{Version: PlanVersion, ProjectID: s.Project.Config.ProjectID, Goals: closure.Goals, RequestedChapterScope: closure.RequestedChapterScope, SearchedChapterScope: closure.SearchedChapterScope, RequiredScopeExpansion: closure.RequiredScopeExpansion, ContextSignature: contextSignature, Tasks: []PlannedTask{}, Outputs: []OutputDecision{}, SelectionRequired: []SelectionRequirement{}, SelectionRevisions: map[string]string{}}
	if closure.RequiredScopeExpansion != nil {
		return plan, nil
	}
	evidenceLimit, submissionLimit, err := s.limits()
	if err != nil {
		return Plan{}, err
	}
	inputSignatures := []string{PlanVersion, ContractVersion, InstructionVersion}
	scheduled := map[string]bool{}
	blocked := map[string]bool{}
	for _, work := range closure.Tasks {
		for _, key := range work.Dependencies {
			plan.SelectionRevisions[key] = resolver.epochs[key]
		}
		source, refs, synced, err := resolver.inputs.workInputs(work)
		if err != nil {
			return Plan{}, err
		}
		if !synced {
			return Plan{}, fmt.Errorf("%w: %s", ErrNotSynchronized, work.LogicalKey)
		}
		inputSignatures = append(inputSignatures, work.LogicalKey, source)
		selected, err := resolver.selected(work)
		if err != nil {
			var selection *selectionError
			if !errors.As(err, &selection) {
				return Plan{}, err
			}
			if !request.Force {
				if !blocked[selection.Requirement.LogicalKey] {
					plan.SelectionRequired = append(plan.SelectionRequired, selection.Requirement)
				}
				blocked[work.LogicalKey] = true
				plan.Outputs = append(plan.Outputs, OutputDecision{Work: work, State: "selection_required", Reason: err.Error()})
				continue
			}
		}
		decision := OutputDecision{Work: work, State: "missing", Reason: "no validated output with current inputs"}
		if selected != nil {
			decision.State = "fresh"
			decision.Reason = "reusable validated task result"
			decision.TaskID = selected.task.ID
			if selected.record != nil {
				decision.CandidateID = selected.record.ID
			}
		} else if resolver.hasHistory(work.LogicalKey) {
			decision.State = "stale"
			decision.Reason = "previous output does not match current source, context, contract or prerequisites"
		}
		if request.Force {
			decision.State = "refresh"
			decision.Reason = "explicit refresh of the dependency closure"
		}
		plan.Outputs = append(plan.Outputs, decision)
		if selected != nil && !request.Force {
			continue
		}
		deps := []Dependency{}
		for _, key := range work.Dependencies {
			dep := Dependency{LogicalKey: key}
			if !scheduled[key] {
				dependencyWork, err := resolver.work(key)
				if err != nil {
					return Plan{}, err
				}
				previous, err := resolver.selected(dependencyWork)
				if err != nil {
					return Plan{}, err
				}
				if previous != nil {
					dep = previous.dependency()
				}
			}
			deps = append(deps, dep)
		}
		contract, err := NewContract(work.Kind, work.LogicalKey, work.ChapterID, source, contextSignature, refs, deps)
		if err != nil {
			return Plan{}, err
		}
		contract.MaxSubmissionBytes = submissionLimit
		contract.SelectionSignature = selectionSignature(deps)
		if err := checkEvidenceBudget(contract, evidenceLimit); err != nil {
			return Plan{}, err
		}
		raw, err := json.Marshal(contract)
		if err != nil {
			return Plan{}, err
		}
		instruction := Instruction(contract)
		plan.Tasks = append(plan.Tasks, PlannedTask{Work: work, Signature: hashParts(string(raw), instruction), Instruction: instruction, Contract: contract})
		scheduled[work.LogicalKey] = true
	}
	plan.SourceSignature = hashParts(inputSignatures...)
	// The key depends on the complete requested closure's immutable source and
	// context, not task progress. Repeating a request resumes the same run.
	request.Force = false
	request.Goals = closure.Goals
	requestData, _ := json.Marshal(request)
	epochData, _ := json.Marshal(plan.SelectionRevisions)
	plan.RequestSignature = hashParts(PlanVersion, string(requestData), plan.SourceSignature, contextSignature, fmt.Sprint(evidenceLimit), fmt.Sprint(submissionLimit), string(epochData))
	return plan, nil
}

func (s *Service) limits() (int, int, error) {
	evidence := s.Project.Config.Task.EvidenceLimitBytes
	if evidence == 0 {
		evidence = retrieval.DefaultEvidenceBytes
	}
	if evidence < 1 || evidence > retrieval.MaxEvidenceBytes {
		return 0, 0, fmt.Errorf("task.evidence_limit_bytes must be between 1 and %d", retrieval.MaxEvidenceBytes)
	}
	submission := s.Project.Config.Task.SubmissionLimitBytes
	if submission == 0 {
		submission = MaxSubmissionBytes
	}
	if submission < 1 || submission > MaxSubmissionBytes {
		return 0, 0, fmt.Errorf("task.submission_limit_bytes must be between 1 and %d", MaxSubmissionBytes)
	}
	return evidence, submission, nil
}

func checkEvidenceBudget(c Contract, limit int) error {
	data, err := json.Marshal(struct {
		Evidence     []Citation   `json:"evidence"`
		Dependencies []Dependency `json:"dependencies"`
	}{c.AllowedEvidence, c.Dependencies})
	if err != nil {
		return err
	}
	if len(c.AllowedEvidence) > 4096 || len(data) > limit {
		return fmt.Errorf("%w: %s requires %d references and %d bytes; increase task.evidence_limit_bytes (maximum %d) or choose a smaller supported scope", ErrEvidenceBudget, c.LogicalKey, len(c.AllowedEvidence), len(data), retrieval.MaxEvidenceBytes)
	}
	return nil
}

func selectionSignature(deps []Dependency) string {
	type identity struct {
		LogicalKey, TaskID, Signature, PayloadHash string
		CandidateID                                string `json:",omitempty"`
	}
	identities := make([]identity, 0, len(deps))
	for _, dep := range deps {
		identities = append(identities, identity{dep.LogicalKey, dep.TaskID, dep.Signature, dep.PayloadHash, dep.CandidateID})
	}
	raw, _ := json.Marshal(identities)
	return hashParts(string(raw))
}

type selectedResult struct {
	task              manuscriptrepo.Task
	contract          Contract
	payload           string
	record            *candidate.Record
	selectionRevision string
}

func (r *selectedResult) dependency() Dependency {
	// RawMessage is compacted/escaped when its containing contract is encoded.
	// Canonicalize here so dependency identity survives persistence and pretty
	// host JSON. Submission idempotency continues to compare the original bytes.
	var value any
	_ = json.Unmarshal([]byte(r.payload), &value)
	payload, _ := json.Marshal(value)
	dep := Dependency{LogicalKey: r.contract.LogicalKey, TaskID: r.task.ID, Signature: r.task.Signature, PayloadHash: hashParts(string(payload)), Payload: payload}
	if r.record != nil {
		dep.CandidateID = r.record.ID
		dep.SelectionRevision = r.selectionRevision
		dep.PayloadHash = r.record.PayloadHash
	}
	return dep
}

type resultResolver struct {
	service          *Service
	repo             *manuscriptrepo.Repository
	inputs           *inputSnapshot
	contextSignature string
	preferredRun     string
	results          []manuscriptrepo.TaskResult
	cache            map[string]*selectedResult
	visiting         map[string]bool
	works            map[string]Work
	published        bool
	records          []candidate.Record
	selections       []candidate.Selection
	epochs           map[string]string
	startEpochs      map[string]string
	reviewEvents     []reviewlog.Event
}

func (s *Service) resolver(repo *manuscriptrepo.Repository, preferredRun, contextSignature string) (*resultResolver, error) {
	return s.resolverMode(repo, preferredRun, contextSignature, true)
}
func (s *Service) resolverMode(repo *manuscriptrepo.Repository, preferredRun, contextSignature string, published bool) (*resultResolver, error) {
	if contextSignature != "" {
		current, err := authorcontext.Signature(s.Project.Dir)
		if err != nil {
			return nil, err
		}
		if current != contextSignature {
			return nil, fmt.Errorf("%w: re-plan with current author context", ErrStaleContext)
		}
	}
	inputs, err := readInputs(s.Project, repo)
	if err != nil {
		return nil, err
	}
	results, err := repo.CompletedTaskResults()
	if err != nil {
		return nil, err
	}
	records, err := candidate.Load(s.Project.Dir)
	if err != nil {
		return nil, err
	}
	if err := checkCompletedPublications(repo, records, results); err != nil {
		return nil, err
	}
	selections, err := candidate.LoadSelections(s.Project.Dir)
	if err != nil {
		return nil, err
	}
	events, err := reviewlog.Load(s.Project.Path("reviews/decisions.jsonl"))
	if err != nil {
		return nil, err
	}
	epochs := map[string]string{}
	for _, event := range selections {
		epochs[event.LogicalKey] = event.ID
	}
	startEpochs := map[string]string{}
	if preferredRun != "" {
		status, err := repo.Status(preferredRun)
		if err != nil {
			return nil, err
		}
		var scope runScope
		if err := json.Unmarshal([]byte(status.Run.ScopeJSON), &scope); err != nil {
			return nil, err
		}
		if scope.SelectionRevisions != nil {
			startEpochs = scope.SelectionRevisions
		}
	}
	return &resultResolver{service: s, repo: repo, inputs: inputs, contextSignature: contextSignature, preferredRun: preferredRun, results: results, cache: map[string]*selectedResult{}, visiting: map[string]bool{}, works: map[string]Work{}, published: published, records: records, selections: selections, epochs: epochs, startEpochs: startEpochs, reviewEvents: events}, nil
}

func (r *resultResolver) work(key string) (Work, error) {
	if work, ok := r.works[key]; ok {
		return work, nil
	}
	closure, err := BuildClosure(Request{Goals: Goals()}, r.inputs.ChapterIDs)
	if err != nil {
		return Work{}, err
	}
	for _, work := range closure.Tasks {
		r.works[work.LogicalKey] = work
	}
	work, ok := r.works[key]
	if !ok {
		return Work{}, fmt.Errorf("%w: unknown logical output %s", ErrStaleInputs, key)
	}
	return work, nil
}

func (r *resultResolver) selected(work Work) (*selectedResult, error) {
	if r.published {
		return r.selectedCandidate(work)
	}
	if result, ok := r.cache[work.LogicalKey]; ok {
		return result, nil
	}
	if r.visiting[work.LogicalKey] {
		return nil, errors.New("invalid cyclic analysis prerequisite")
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
		selected, err := r.selected(dependencyWork)
		if err != nil {
			return nil, err
		}
		if selected == nil {
			r.cache[work.LogicalKey] = nil
			return nil, nil
		}
		deps = append(deps, selected.dependency())
	}
	// A deliberate refresh consumes its own completed prerequisites. Outside
	// that run, the first fresh result remains the effective task proposal;
	// candidate alternatives and author selection are introduced in Phase 5B.
	effective, revision, found, err := candidate.EffectiveState(r.records, r.selections, work.LogicalKey)
	if err != nil {
		return nil, err
	}
	for _, prefer := range []bool{true, false} {
		for _, result := range r.results {
			if found && revision != "" && result.Task.ID != effective.TaskID {
				continue
			}
			if (result.Task.RunID == r.preferredRun) != prefer {
				continue
			}
			if result.Task.ContractJSON == "" {
				continue
			}
			c, err := DecodeContract(result.Task.ContractJSON)
			if err != nil {
				continue
			}
			if c.LogicalKey != work.LogicalKey || c.Kind != work.Kind || c.ChapterID != work.ChapterID || c.SourceSignature != source || c.ContextSignature != r.contextSignature || c.SelectionSignature != selectionSignature(deps) {
				continue
			}
			if !dependenciesEqual(c.Dependencies, deps) {
				continue
			}
			if !sameEvidenceWindow(c.AllowedEvidence, refs) {
				continue
			}
			if err := ValidateResult(c, []byte(result.PayloadJSON)); err != nil {
				continue
			}
			if err := r.resolveEvidence(c); err != nil {
				continue
			}
			chosen := &selectedResult{task: result.Task, contract: c, payload: result.PayloadJSON}
			r.cache[work.LogicalKey] = chosen
			return chosen, nil
		}
	}
	r.cache[work.LogicalKey] = nil
	return nil, nil
}

func (r *resultResolver) hasHistory(key string) bool {
	for _, result := range r.results {
		var c Contract
		if json.Unmarshal([]byte(result.Task.ContractJSON), &c) == nil && c.LogicalKey == key {
			return true
		}
	}
	return false
}

func dependenciesEqual(a, b []Dependency) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].LogicalKey != b[i].LogicalKey || a[i].TaskID != b[i].TaskID || a[i].Signature != b[i].Signature || a[i].PayloadHash != b[i].PayloadHash || string(a[i].Payload) != string(b[i].Payload) {
			return false
		}
		if a[i].CandidateID != b[i].CandidateID {
			return false
		}
	}
	return true
}

func (r *resultResolver) validateTask(c Contract, prepare bool) (Contract, error) {
	work, err := r.work(c.LogicalKey)
	if err != nil {
		return Contract{}, err
	}
	if work.Kind != c.Kind || work.ChapterID != c.ChapterID {
		return Contract{}, fmt.Errorf("%w: task scope does not match registered output", ErrStaleInputs)
	}
	source, refs, synced, err := r.inputs.workInputs(work)
	if err != nil {
		return Contract{}, err
	}
	if !synced || source != c.SourceSignature {
		return Contract{}, fmt.Errorf("%w: %s source changed; synchronize and re-plan", ErrStaleInputs, c.LogicalKey)
	}
	if !prepare && !sameEvidenceWindow(c.AllowedEvidence, refs) {
		return Contract{}, fmt.Errorf("%w: issued evidence window no longer matches task scope", ErrStaleInputs)
	}
	deps := []Dependency{}
	for _, key := range work.Dependencies {
		dependencyWork, err := r.work(key)
		if err != nil {
			return Contract{}, err
		}
		selected, err := r.selected(dependencyWork)
		if err != nil {
			return Contract{}, err
		}
		if selected == nil {
			return Contract{}, fmt.Errorf("%w: %s", ErrMissingPrerequisite, key)
		}
		deps = append(deps, selected.dependency())
	}
	if prepare {
		if len(c.Dependencies) != len(deps) {
			return Contract{}, fmt.Errorf("%w: dependency closure changed", ErrStaleInputs)
		}
		for i, pinned := range c.Dependencies {
			if pinned.LogicalKey != deps[i].LogicalKey || (pinned.TaskID != "" && !dependenciesEqual([]Dependency{pinned}, []Dependency{deps[i]})) {
				return Contract{}, fmt.Errorf("%w: selected prerequisite changed", ErrStaleInputs)
			}
		}
		c.Dependencies = deps
		c.SelectionSignature = selectionSignature(deps)
		c.AllowedEvidence = refs
		limit, _, err := r.service.limits()
		if err != nil {
			return Contract{}, err
		}
		if err := checkEvidenceBudget(c, limit); err != nil {
			return Contract{}, err
		}
	} else if c.SelectionSignature != selectionSignature(deps) || !dependenciesEqual(c.Dependencies, deps) {
		return Contract{}, fmt.Errorf("%w: selected prerequisite changed", ErrStaleInputs)
	}
	if err := r.resolveEvidence(c); err != nil {
		return Contract{}, err
	}
	return c, nil
}

func (r *resultResolver) resolveEvidence(c Contract) error {
	for _, ref := range c.AllowedEvidence {
		historical, err := r.repo.ResolveParagraphRevision(ref.ParagraphID, ref.ParagraphRevisionID, ref.SourceRevisionID)
		if err != nil {
			return fmt.Errorf("%w: issued historical evidence does not resolve: %v", ErrStaleInputs, err)
		}
		if c.ChapterID != "" && historical.ChapterID != c.ChapterID {
			return fmt.Errorf("%w: issued evidence is outside chapter scope", ErrStaleInputs)
		}
	}
	return nil
}

func sameEvidenceWindow(a, b []Citation) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ParagraphID != b[i].ParagraphID || a[i].ParagraphRevisionID != b[i].ParagraphRevisionID {
			return false
		}
	}
	return true
}
