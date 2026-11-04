package manuscriptrepo

import (
	"database/sql"
	"errors"
	"fmt"
)

// TaskByID reads a task and its immutable run inputs without issuing work.
func (r *Repository) TaskByID(taskID string) (Task, error) {
	var task Task
	err := r.db.QueryRow(`SELECT t.id, t.run_id, t.ordinal, t.task_signature, t.instruction,
		r.source_signature, t.status FROM analysis_tasks t JOIN analysis_runs r ON r.id = t.run_id WHERE t.id = ?`, taskID).Scan(
		&task.ID, &task.RunID, &task.Ordinal, &task.Signature, &task.Instruction, &task.SourceSignature, &task.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, fmt.Errorf("analysis task %q: %w", taskID, ErrNotFound)
	}
	if err != nil {
		return Task{}, fmt.Errorf("read analysis task: %w", err)
	}
	return task, nil
}
