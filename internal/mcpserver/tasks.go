package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/retrieval"
)

type runArgs struct {
	RunID string `json:"run_id" jsonschema:"Exact run ID returned by compile start"`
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
	RunID      string        `json:"run_id"`
	Status     string        `json:"status"`
	TaskCounts taskCounts    `json:"task_counts"`
	Tasks      []taskSummary `json:"tasks"`
}

func (t chapterTools) status(ctx context.Context, input runArgs) (runStatus, error) {
	if err := validateInputID(input.RunID, "run_id"); err != nil {
		return runStatus{}, err
	}
	_, repo, err := t.openRepository(ctx)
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
	for _, task := range tasks {
		result.Tasks = append(result.Tasks, summarizeDurableTask(task))
	}
	return result, nil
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
	if status.Run.PlanVersion != analysis.PlanVersion || status.Run.Goal != sceneGoal ||
		json.Unmarshal([]byte(status.Run.ScopeJSON), &scope) != nil || len(scope.Request.Goals) != 1 ||
		scope.Request.Goals[0] != sceneGoal || scope.Request.ChapterID == "" || scope.Request.ExpandScope || scope.Request.AuthorContext || scope.ContextSignature != "" {
		return manuscriptrepo.Status{}, invalidRequest("This tool supports scene analysis for one chapter using manuscript evidence. Use the local Story CLI for this run.")
	}
	counts := status.TaskCounts
	if counts.Ready+counts.Issued+counts.Completed+counts.Cancelled > 1 {
		return manuscriptrepo.Status{}, invalidRequest("This run has multiple tasks. Use the local Story CLI for this run.")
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
	if _, err := supportedRun(repo, task.RunID); err != nil {
		return nil, manuscriptrepo.Task{}, err
	}
	return analysis.New(p), task, nil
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
