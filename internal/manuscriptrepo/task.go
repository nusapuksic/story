package manuscriptrepo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// TaskByID reads a task and its immutable run inputs without issuing work.
func (r *Repository) TaskByID(taskID string) (Task, error) {
	return r.taskByID(context.Background(), taskID, false)
}

// IssuedTaskByID reads only a task that was actually issued. Completed and
// cancelled work retains its issuance record.
func (r *Repository) IssuedTaskByID(ctx context.Context, taskID string) (Task, error) {
	return r.taskByID(ctx, taskID, true)
}

func (r *Repository) taskByID(ctx context.Context, taskID string, issuedOnly bool) (Task, error) {
	query := `SELECT t.id, t.run_id, t.ordinal, t.task_signature, t.instruction,
		r.source_signature, t.contract_json, t.status FROM analysis_tasks t JOIN analysis_runs r ON r.id = t.run_id WHERE t.id = ?`
	if issuedOnly {
		query += ` AND t.issued_at IS NOT NULL`
	}
	var task Task
	err := r.db.QueryRowContext(ctx, query, taskID).Scan(
		&task.ID, &task.RunID, &task.Ordinal, &task.Signature, &task.Instruction, &task.SourceSignature, &task.ContractJSON, &task.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, fmt.Errorf("analysis task %q: %w", taskID, ErrNotFound)
	}
	if err != nil {
		return Task{}, fmt.Errorf("read analysis task: %w", err)
	}
	return task, nil
}

// Tasks lists a run's durable tasks in issuance order without changing state.
func (r *Repository) Tasks(runID string) ([]Task, error) {
	if _, err := readRun(r.db, runID); err != nil {
		return nil, err
	}
	rows, err := r.db.Query(`SELECT t.id, t.run_id, t.ordinal, t.task_signature, t.instruction,
		r.source_signature, t.contract_json, t.status FROM analysis_tasks t JOIN analysis_runs r ON r.id = t.run_id WHERE t.run_id = ? ORDER BY t.ordinal`, runID)
	if err != nil {
		return nil, fmt.Errorf("list analysis tasks: %w", err)
	}
	defer rows.Close()
	tasks := []Task{}
	for rows.Next() {
		var task Task
		if err := rows.Scan(&task.ID, &task.RunID, &task.Ordinal, &task.Signature, &task.Instruction, &task.SourceSignature, &task.ContractJSON, &task.Status); err != nil {
			return nil, fmt.Errorf("read analysis task: %w", err)
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

// TaskResult retains the immutable task inputs beside one accepted submission.
type TaskResult struct {
	Task                Task
	SubmissionSignature string
	PayloadJSON         string
}

// CompletedTaskResults returns accepted results in publication order, with
// deterministic task/key tie breakers when submission timestamps match.
// The analysis service decides whether their input signatures are reusable.
func (r *Repository) CompletedTaskResults() ([]TaskResult, error) {
	rows, err := r.db.Query(`SELECT t.id, t.run_id, t.ordinal, t.task_signature, t.instruction,
		r.source_signature, t.contract_json, t.status, s.submission_signature, s.payload_json
		FROM analysis_tasks t JOIN analysis_runs r ON r.id = t.run_id
		JOIN task_submissions s ON s.task_id = t.id WHERE t.status = ?
		ORDER BY substr(s.submitted_at, 1, 19), CAST(substr(s.submitted_at, 20) AS REAL),
			t.id, s.submission_signature`, RunStatusCompleted)
	if err != nil {
		return nil, fmt.Errorf("list completed analysis results: %w", err)
	}
	defer rows.Close()
	results := []TaskResult{}
	for rows.Next() {
		var result TaskResult
		task := &result.Task
		if err := rows.Scan(&task.ID, &task.RunID, &task.Ordinal, &task.Signature, &task.Instruction, &task.SourceSignature, &task.ContractJSON, &task.Status, &result.SubmissionSignature, &result.PayloadJSON); err != nil {
			return nil, fmt.Errorf("read completed analysis result: %w", err)
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

// TaskSubmission reads an exact idempotency key without interpreting freshness.
func (r *Repository) TaskSubmission(taskID, key string) (string, bool, error) {
	var payload string
	err := r.db.QueryRow(`SELECT payload_json FROM task_submissions WHERE task_id = ? AND submission_signature = ?`, taskID, key).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read task submission: %w", err)
	}
	return payload, true, nil
}

// PrepareTask freezes dependency-derived inputs before issuance. The expected
// signature is a compare-and-swap guard: issued tasks and changed plans cannot
// have their contracts rewritten by a racing preparation.
func (r *Repository) PrepareTask(taskID, expectedSignature, signature, instruction, contractJSON string) error {
	if strings.TrimSpace(expectedSignature) == "" || strings.TrimSpace(signature) == "" || strings.TrimSpace(instruction) == "" || !json.Valid([]byte(contractJSON)) {
		return errors.New("prepare analysis task: expected signature, signature, instruction and valid contract JSON are required")
	}
	result, err := r.db.Exec(`UPDATE analysis_tasks SET task_signature = ?, instruction = ?, contract_json = ?, updated_at = ?
		WHERE id = ? AND task_signature = ? AND status = ?`, signature, instruction, contractJSON, nowUTC(), taskID, expectedSignature, RunStatusReady)
	if err != nil {
		return fmt.Errorf("prepare analysis task: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("prepare analysis task: %w", err)
	}
	if changed == 0 {
		if _, err := r.TaskByID(taskID); err != nil {
			return err
		}
		return fmt.Errorf("prepare analysis task: task is no longer ready with its expected signature: %w", ErrInvalidState)
	}
	return nil
}
