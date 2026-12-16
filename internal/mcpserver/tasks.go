package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/retrieval"
)

type runArgs struct {
	RunID string `json:"run_id" jsonschema:"Exact run ID returned by compile start"`
}

type statusArgs struct {
	RunID  string `json:"run_id" jsonschema:"Exact run ID returned by compile start"`
	Cursor string `json:"cursor,omitempty" jsonschema:"Next cursor from the preceding status page"`
}

type taskReadArgs struct {
	TaskID string `json:"task_id" jsonschema:"Exact issued task ID"`
	Cursor string `json:"cursor,omitempty" jsonschema:"Next cursor from the preceding response for this task"`
}

type taskSubmitArgs struct {
	TaskID         string `json:"task_id" jsonschema:"Exact issued task ID"`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Stable key for retries of these exact submission bytes"`
	SubmissionJSON string `json:"submission_json" jsonschema:"Complete result JSON as a string. Preserve its exact bytes on retry"`
}

type taskSummary struct {
	TaskID    string `json:"task_id"`
	RunID     string `json:"run_id"`
	Signature string `json:"signature"`
	Status    string `json:"status"`
}

func summarizeDurableTask(t manuscriptrepo.Task) taskSummary {
	return taskSummary{TaskID: t.ID, RunID: t.RunID, Signature: t.Signature, Status: t.Status}
}

func summarizeTask(t *analysis.TaskView) *taskSummary {
	if t == nil {
		return nil
	}
	summary := summarizeDurableTask(t.Task)
	return &summary
}

type nextReceipt struct {
	RunID    string       `json:"run_id"`
	NextTask *taskSummary `json:"next_task,omitempty"`
}

func (t chapterTools) next(ctx context.Context, input runArgs) (nextReceipt, error) {
	if err := validateInputID(input.RunID, "run_id"); err != nil {
		return nextReceipt{}, err
	}
	p, repo, err := t.openRepository(ctx)
	if err != nil {
		return nextReceipt{}, err
	}
	_, err = supportedRun(repo, input.RunID)
	repo.Close()
	if err != nil {
		return nextReceipt{}, err
	}
	task, err := analysis.New(p).NextContext(ctx, input.RunID)
	if err != nil {
		return nextReceipt{}, err
	}
	return nextReceipt{RunID: input.RunID, NextTask: summarizeTask(task)}, nil
}

type taskCounts struct {
	Ready     int `json:"ready"`
	Issued    int `json:"issued"`
	Completed int `json:"completed"`
	Cancelled int `json:"cancelled"`
}

type runStatus struct {
	RunID                 string        `json:"run_id"`
	Status                string        `json:"status"`
	TaskCounts            taskCounts    `json:"task_counts"`
	TotalTasks            int           `json:"total_tasks"`
	Tasks                 []taskSummary `json:"tasks"`
	TaskSummariesComplete bool          `json:"task_summaries_complete"`
	NextCursor            string        `json:"next_cursor,omitempty"`
}

const statusTaskLimit = 32

type statusCursor struct {
	Version   int    `json:"v"`
	ProjectID string `json:"project_id"`
	RunID     string `json:"run_id"`
	Signature string `json:"signature"`
	Offset    int    `json:"offset"`
}

func (t chapterTools) status(ctx context.Context, input statusArgs) (runStatus, error) {
	if err := validateInputID(input.RunID, "run_id"); err != nil {
		return runStatus{}, err
	}
	if len(input.Cursor) > 8192 {
		return runStatus{}, retrieval.ErrInvalidCursor
	}
	p, repo, err := t.openRepository(ctx)
	if err != nil {
		return runStatus{}, err
	}
	defer repo.Close()
	status, err := supportedRun(repo, input.RunID)
	if err != nil {
		return runStatus{}, err
	}
	tasks, err := repo.Tasks(input.RunID)
	if err != nil {
		return runStatus{}, err
	}
	counts := status.TaskCounts
	result := runStatus{RunID: status.Run.ID, Status: status.Run.Status, Tasks: []taskSummary{},
		TaskCounts: taskCounts{Ready: counts.Ready, Issued: counts.Issued, Completed: counts.Completed, Cancelled: counts.Cancelled}}
	result.TotalTasks = len(tasks)
	cursor := statusCursor{Version: 1, ProjectID: p.Config.ProjectID, RunID: input.RunID, Signature: taskSummarySignature(tasks)}
	if input.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(input.Cursor)
		var previous statusCursor
		if err != nil || json.Unmarshal(raw, &previous) != nil || previous.Version != cursor.Version || previous.ProjectID != cursor.ProjectID || previous.RunID != cursor.RunID || previous.Offset < 0 {
			return runStatus{}, retrieval.ErrInvalidCursor
		}
		if previous.Signature != cursor.Signature {
			return runStatus{}, retrieval.ErrStaleCursor
		}
		cursor.Offset = previous.Offset
	}
	if cursor.Offset > len(tasks) {
		return runStatus{}, retrieval.ErrInvalidCursor
	}
	end := min(cursor.Offset+statusTaskLimit, len(tasks))
	for _, task := range tasks[cursor.Offset:end] {
		result.Tasks = append(result.Tasks, summarizeDurableTask(task))
	}
	result.TaskSummariesComplete = end == len(tasks)
	if !result.TaskSummariesComplete {
		cursor.Offset = end
		raw, err := json.Marshal(cursor)
		if err != nil {
			return runStatus{}, err
		}
		result.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	return result, nil
}

func taskSummarySignature(tasks []manuscriptrepo.Task) string {
	summaries := make([]taskSummary, 0, len(tasks))
	for _, task := range tasks {
		summaries = append(summaries, summarizeDurableTask(task))
	}
	data, _ := json.Marshal(summaries)
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func supportedRun(repo *manuscriptrepo.Repository, runID string) (manuscriptrepo.Status, error) {
	status, err := repo.Status(runID)
	if err != nil {
		return manuscriptrepo.Status{}, err
	}
	var scope struct {
		Request          analysis.Request `json:"request"`
		ContextSignature string           `json:"context_signature"`
	}
	if status.Run.PlanVersion != analysis.PlanVersion || json.Unmarshal([]byte(status.Run.ScopeJSON), &scope) != nil || len(scope.Request.Goals) == 0 {
		return manuscriptrepo.Status{}, invalidRequest("This tool supports only current Story analysis runs with a registered goal and scope.")
	}
	chapterIDs := []string{"story-scope-one", "story-scope-two"}
	if scope.Request.ChapterID != "" {
		chapterIDs[0] = scope.Request.ChapterID
		if chapterIDs[1] == scope.Request.ChapterID {
			chapterIDs[1] = "story-scope-other"
		}
	}
	closure, err := analysis.BuildClosure(scope.Request, chapterIDs)
	if err != nil || closure.RequiredScopeExpansion != nil || status.Run.Goal != strings.Join(closure.Goals, ",") {
		return manuscriptrepo.Status{}, invalidRequest("The stored analysis scope is invalid or requires replanning. Use a current Story plan.")
	}
	return status, nil
}

func (t chapterTools) sceneTask(ctx context.Context, taskID string) (*analysis.Service, manuscriptrepo.Task, error) {
	if err := validateInputID(taskID, "task_id"); err != nil {
		return nil, manuscriptrepo.Task{}, err
	}
	p, repo, err := t.openRepository(ctx)
	if err != nil {
		return nil, manuscriptrepo.Task{}, err
	}
	defer repo.Close()
	task, err := repo.TaskByID(taskID)
	if err != nil {
		return nil, manuscriptrepo.Task{}, err
	}
	run, err := supportedRun(repo, task.RunID)
	if err != nil {
		return nil, manuscriptrepo.Task{}, err
	}
	if err := supportedTask(run, task); err != nil {
		return nil, manuscriptrepo.Task{}, err
	}
	return analysis.New(p), task, nil
}

func supportedTask(run manuscriptrepo.Status, task manuscriptrepo.Task) error {
	if task.RunID != run.Run.ID {
		return invalidRequest("The task does not belong to this analysis run.")
	}
	contract, err := analysis.DecodeContract(task.ContractJSON)
	if err != nil {
		return invalidRequest("A stored task has an invalid registered contract.")
	}
	var scope struct {
		Request analysis.Request `json:"request"`
	}
	if json.Unmarshal([]byte(run.Run.ScopeJSON), &scope) != nil {
		return invalidRequest("The stored analysis scope is invalid.")
	}
	chapterIDs := []string{"story-scope-one", "story-scope-two"}
	if scope.Request.ChapterID != "" {
		chapterIDs[0] = scope.Request.ChapterID
		if chapterIDs[1] == scope.Request.ChapterID {
			chapterIDs[1] = "story-scope-other"
		}
	}
	closure, err := analysis.BuildClosure(scope.Request, chapterIDs)
	if err != nil || closure.RequiredScopeExpansion != nil {
		return invalidRequest("The stored analysis scope is invalid or requires replanning.")
	}
	allowedKinds := map[string]bool{}
	for _, work := range closure.Tasks {
		allowedKinds[work.Kind] = true
	}
	logicalKeyOK := contract.ChapterID != "" && contract.LogicalKey == contract.Kind+":"+contract.ChapterID
	if contract.Kind == "book-summary" && contract.ChapterID == "" && contract.LogicalKey == "book-summary:book" {
		logicalKeyOK = true
	}
	if !allowedKinds[contract.Kind] || !logicalKeyOK {
		return invalidRequest("The task does not match the registered analysis goals.")
	}
	scopeExpansionAuthorized := scope.Request.ExpandScope && scope.Request.ChapterID != "" && len(closure.SearchedChapterScope) > 1
	if scope.Request.ChapterID != "" && contract.ChapterID != scope.Request.ChapterID && !scopeExpansionAuthorized {
		return invalidRequest("The task exceeds the authorized chapter scope.")
	}
	return nil
}

type issuedContract struct {
	Version            string         `json:"version"`
	InstructionVersion string         `json:"instruction_version"`
	Kind               string         `json:"kind"`
	LogicalKey         string         `json:"logical_key"`
	ChapterID          string         `json:"chapter_id"`
	SourceSignature    string         `json:"source_signature"`
	SelectionSignature string         `json:"selection_signature,omitempty"`
	Instruction        string         `json:"instruction"`
	ResponseSchema     map[string]any `json:"response_schema"`
	MaxSubmissionBytes int            `json:"max_submission_bytes"`
}

type taskPage struct {
	Task     taskSummary                         `json:"task"`
	Contract *issuedContract                     `json:"contract,omitempty"`
	Evidence []manuscriptrepo.ParagraphReference `json:"evidence"`
	Offset   int                                 `json:"offset"`
	pageInfo
}

type taskCursor struct {
	Version   int    `json:"v"`
	ProjectID string `json:"project_id"`
	TaskID    string `json:"task_id"`
	Signature string `json:"signature"`
	Offset    int    `json:"offset"`
}

func (t chapterTools) read(ctx context.Context, input taskReadArgs) (taskPage, error) {
	svc, _, err := t.sceneTask(ctx, input.TaskID)
	if err != nil {
		return taskPage{}, err
	}
	task, err := svc.ReadIssuedTask(ctx, input.TaskID)
	if err != nil {
		return taskPage{}, err
	}
	cursor := taskCursor{Version: 1, ProjectID: svc.Project.Config.ProjectID, TaskID: input.TaskID, Signature: task.Signature}
	if input.Cursor != "" {
		if len(input.Cursor) > 1024 {
			return taskPage{}, retrieval.ErrInvalidCursor
		}
		raw, err := base64.RawURLEncoding.DecodeString(input.Cursor)
		var previous taskCursor
		if err != nil || json.Unmarshal(raw, &previous) != nil || previous.Version != cursor.Version ||
			previous.ProjectID != cursor.ProjectID || previous.TaskID != cursor.TaskID || previous.Offset < 1 || previous.Offset >= len(task.Evidence) {
			return taskPage{}, retrieval.ErrInvalidCursor
		}
		if previous.Signature != cursor.Signature {
			return taskPage{}, retrieval.ErrStaleCursor
		}
		cursor.Offset = previous.Offset
	}
	result := taskPage{
		Task:   taskSummary{TaskID: task.TaskID, RunID: task.RunID, Signature: task.Signature, Status: task.Status},
		Offset: cursor.Offset, Evidence: []manuscriptrepo.ParagraphReference{},
		pageInfo: pageInfo{TotalRecords: len(task.Evidence), ByteAccounting: recordByteAccounting},
	}
	if cursor.Offset == 0 {
		c := task.Contract
		var schema map[string]any
		if err := json.Unmarshal(c.ResponseSchema, &schema); err != nil {
			return taskPage{}, err
		}
		result.Contract = &issuedContract{Version: c.Version, InstructionVersion: c.InstructionVersion, Kind: c.Kind,
			LogicalKey: c.LogicalKey, ChapterID: c.ChapterID, SourceSignature: c.SourceSignature, SelectionSignature: c.SelectionSignature,
			Instruction: task.Instruction, ResponseSchema: schema, MaxSubmissionBytes: c.MaxSubmissionBytes}
	}
	for _, ref := range task.Evidence[cursor.Offset:] {
		raw, err := json.Marshal(ref)
		if err != nil {
			return taskPage{}, err
		}
		if len(result.Evidence) > 0 && (len(result.Evidence) == pageRecords || result.ReturnedBytes+len(raw) > pageBytes) {
			break
		}
		if len(raw) > maxEvidenceBytes {
			return taskPage{}, oversizedRecord(len(raw))
		}
		result.Evidence = append(result.Evidence, ref)
		result.ReturnedBytes += len(raw)
	}
	result.ReturnedRecords = len(result.Evidence)
	cursor.Offset += result.ReturnedRecords
	result.Complete = cursor.Offset == len(task.Evidence)
	if !result.Complete {
		raw, _ := json.Marshal(cursor)
		result.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	return result, nil
}

type submitReceipt struct {
	TaskID   string `json:"task_id"`
	RunID    string `json:"run_id"`
	Accepted bool   `json:"accepted"`
}

func (t chapterTools) submit(ctx context.Context, input taskSubmitArgs) (submitReceipt, error) {
	if err := validateInputID(input.IdempotencyKey, "idempotency_key"); err != nil {
		return submitReceipt{}, err
	}
	if input.SubmissionJSON == "" || len(input.SubmissionJSON) > analysis.MaxSubmissionBytes {
		return submitReceipt{}, problem{Code: "invalid_submission", Message: "submission_json must be a nonempty string within the UTF-8 byte limit.", MaxBytes: analysis.MaxSubmissionBytes}
	}
	svc, task, err := t.sceneTask(ctx, input.TaskID)
	if err != nil {
		return submitReceipt{}, err
	}
	if err := svc.SubmitContext(ctx, task.ID, input.IdempotencyKey, []byte(input.SubmissionJSON)); err != nil {
		return submitReceipt{}, err
	}
	return submitReceipt{TaskID: task.ID, RunID: task.RunID, Accepted: true}, nil
}
