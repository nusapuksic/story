// Package manuscriptrepo owns the durable manuscript database.
//
// Unlike the .story/index.sqlite search projection, this database is
// canonical project state. Callers must use explicit synchronization and
// migration operations to change it; rebuilding a derived index must never
// replace this file.
package manuscriptrepo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/pathpolicy"

	_ "modernc.org/sqlite"
)

const (
	// CurrentSchemaVersion is the newest durable manuscript schema understood
	// by this build.
	CurrentSchemaVersion = 6
	defaultStorageFormat = "story-durable-v1"
	// LegacyPlanVersion identifies generic tasks preserved from the foundation.
	LegacyPlanVersion = "legacy-generic-v1"
)

var (
	// ErrNotInitialized indicates that a project has no durable manuscript
	// database yet. It is distinct from a corrupt database so callers can
	// offer the appropriate migration or recovery guidance.
	ErrNotInitialized = errors.New("durable manuscript repository is not initialized")
	// ErrUnsupportedSchema indicates data created by a newer Story build.
	ErrUnsupportedSchema = errors.New("unsupported durable manuscript schema")
	// ErrStorageUpgradeRequired requires an explicit, locked Upgrade operation.
	ErrStorageUpgradeRequired = errors.New("storage_upgrade_required: run story project upgrade")
	// ErrNotFound is returned when a durable run or task does not exist.
	ErrNotFound = errors.New("durable manuscript record not found")
	// ErrInvalidState is returned when an operation is incompatible with the
	// current run or task state.
	ErrInvalidState = errors.New("invalid durable manuscript record state")
	// ErrSignatureConflict is returned when an idempotency signature is reused
	// for different immutable input.
	ErrSignatureConflict = errors.New("durable manuscript signature conflict")
)

// ProjectMetadata is the immutable identity recorded when a repository is
// created. StorageFormat intentionally belongs to the project data format,
// not the executable version.
type ProjectMetadata struct {
	ProjectID     string
	StorageFormat string
}

// Repository is a connection to the durable manuscript database.
type Repository struct {
	db *sql.DB
}

// SchemaError describes the on-disk schema without changing it.
type SchemaError struct {
	Version int
	Current int
}

func (e *SchemaError) Error() string {
	return fmt.Sprintf("durable schema version %d, current %d: %v", e.Version, e.Current, e.Unwrap())
}

func (e *SchemaError) Unwrap() error {
	if e.Version > e.Current {
		return ErrUnsupportedSchema
	}
	return ErrStorageUpgradeRequired
}

// RunStatus values describe the externally visible host-agent workflow
// lifecycle. Story owns this state; no provider is involved in its updates.
const (
	RunStatusReady     = "ready"
	RunStatusIssued    = "issued"
	RunStatusCompleted = "completed"
	RunStatusCancelled = "cancelled"
)

// TaskDefinition is a deterministic task prepared for a run. Signature must
// cover the task contract and its exact input evidence; Instruction is text
// intended for the host agent, not an executable command.
type TaskDefinition struct {
	Signature    string
	Instruction  string
	ContractJSON string
}

// StartRunInput contains the immutable inputs of a requested analysis run.
// RequestSignature must include the goal, scope, source signature, and plan
// contract so retrying the same request is safe.
type StartRunInput struct {
	RequestSignature string
	Goal             string
	ScopeJSON        string
	SourceSignature  string
	PlanVersion      string
	Tasks            []TaskDefinition
}

// Run is durable analysis-run state.
type Run struct {
	ID               string
	RequestSignature string
	Goal             string
	ScopeJSON        string
	SourceSignature  string
	PlanVersion      string
	Status           string
}

// Task is a durable unit of work issued to a host agent.
type Task struct {
	ID              string
	RunID           string
	Ordinal         int
	Signature       string
	Instruction     string
	SourceSignature string
	ContractJSON    string
	Status          string
}

// TaskCounts provides a compact status inventory for a run.
type TaskCounts struct {
	Ready     int
	Issued    int
	Completed int
	Cancelled int
}

// Status is a read-only run view suitable for CLI and MCP adapters.
type Status struct {
	Run        Run
	TaskCounts TaskCounts
}

// Initialize creates or upgrades the repository at path and records the
// project identity. It is safe to call again for the same project.
func Initialize(path string, metadata ProjectMetadata) (*Repository, error) {
	if metadata.ProjectID == "" {
		return nil, errors.New("initialize durable manuscript repository: project ID is required")
	}
	if metadata.StorageFormat == "" {
		metadata.StorageFormat = defaultStorageFormat
	}
	checked, err := pathpolicy.Resolve(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return nil, err
	}
	path = checked
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create durable manuscript repository directory: %w", err)
	}
	repo, err := open(path)
	if err != nil {
		return nil, err
	}
	if err := repo.migrate(); err != nil {
		repo.Close()
		return nil, err
	}
	if err := repo.recordProjectMetadata(metadata); err != nil {
		repo.Close()
		return nil, err
	}
	return repo, nil
}

// Open opens an existing current-schema repository for explicit mutations.
// It never upgrades storage. Upgrade is a separate caller-locked operation.
func Open(path string) (*Repository, error) {
	return openExisting(path, false, false)
}

// OpenReadOnly uses SQLite's read-only mode and never creates or upgrades files.
func OpenReadOnly(path string) (*Repository, error) {
	return openExisting(path, true, false)
}

// Upgrade explicitly applies existing migrations. The caller owns the project
// mutation lock. A successful repository is writable and must be closed.
func Upgrade(path string) (*Repository, error) {
	return openExisting(path, false, true)
}

// SchemaVersion inspects the on-disk migration version without upgrading it.
func SchemaVersion(path string) (int, error) {
	path, err := existingPath(path)
	if err != nil {
		return 0, err
	}
	repo, err := openMode(path, true, false)
	if err != nil {
		return 0, err
	}
	defer repo.Close()
	return repo.schemaVersion()
}

func existingPath(path string) (string, error) {
	checked, err := pathpolicy.Resolve(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(checked)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("open durable manuscript repository %s: %w", path, ErrNotInitialized)
		}
		return "", fmt.Errorf("stat durable manuscript repository %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("durable manuscript repository %s is not a regular file", path)
	}
	return checked, nil
}

func openExisting(path string, readOnly, upgrade bool) (*Repository, error) {
	path, err := existingPath(path)
	if err != nil {
		return nil, err
	}
	repo, err := openMode(path, readOnly, false)
	if err != nil {
		return nil, err
	}
	if upgrade {
		err = repo.migrate()
	} else {
		err = repo.requireCurrentSchema()
	}
	if err != nil {
		repo.Close()
		return nil, err
	}
	return repo, nil
}

func open(path string) (*Repository, error) {
	checked, err := pathpolicy.Resolve(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return nil, err
	}
	return openMode(checked, false, true)
}

func openMode(path string, readOnly, create bool) (*Repository, error) {
	mode := "rw"
	if readOnly {
		mode = "ro"
	}
	// Initialize is the only caller allowed to create a missing database.
	if create {
		mode = "rwc"
	}
	uriPath := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	dsn := (&url.URL{Scheme: "file", Path: uriPath, RawQuery: "mode=" + mode}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open durable manuscript repository %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		db.Close()
		return nil, fmt.Errorf("enable foreign keys for durable manuscript repository %s: %w", path, err)
	}
	return &Repository{db: db}, nil
}

func (r *Repository) schemaVersion() (int, error) {
	var exists int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`).Scan(&exists); err != nil {
		return 0, fmt.Errorf("read durable schema: %w", err)
	}
	if exists == 0 {
		return 0, nil
	}
	var version sql.NullInt64
	if err := r.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		return 0, fmt.Errorf("read durable schema version: %w", err)
	}
	return int(version.Int64), nil
}

func (r *Repository) requireCurrentSchema() error {
	version, err := r.schemaVersion()
	if err != nil {
		return err
	}
	if version != CurrentSchemaVersion {
		return &SchemaError{Version: version, Current: CurrentSchemaVersion}
	}
	var count int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version BETWEEN 1 AND ?`, CurrentSchemaVersion).Scan(&count); err != nil {
		return fmt.Errorf("read durable migrations: %w", err)
	}
	if count != CurrentSchemaVersion {
		return fmt.Errorf("incomplete durable migration history: %w", &SchemaError{Version: version, Current: CurrentSchemaVersion})
	}
	return nil
}

// Close closes the repository connection.
func (r *Repository) Close() error { return r.db.Close() }

// Metadata returns the repository's project identity and storage format.
func (r *Repository) Metadata() (ProjectMetadata, error) {
	var metadata ProjectMetadata
	rows, err := r.db.Query(`SELECT key, value FROM project_metadata WHERE key IN ('project_id', 'storage_format')`)
	if err != nil {
		return ProjectMetadata{}, fmt.Errorf("read durable project metadata: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return ProjectMetadata{}, fmt.Errorf("read durable project metadata: %w", err)
		}
		switch key {
		case "project_id":
			metadata.ProjectID = value
		case "storage_format":
			metadata.StorageFormat = value
		}
	}
	if err := rows.Err(); err != nil {
		return ProjectMetadata{}, fmt.Errorf("read durable project metadata: %w", err)
	}
	if metadata.ProjectID == "" || metadata.StorageFormat == "" {
		return ProjectMetadata{}, fmt.Errorf("read durable project metadata: %w", ErrNotInitialized)
	}
	return metadata, nil
}

// StartRun records a provider-independent plan. Repeating a request with the
// same signature returns its original run without duplicating work.
func (r *Repository) StartRun(input StartRunInput) (Run, bool, error) {
	if input.PlanVersion == "" {
		input.PlanVersion = LegacyPlanVersion
	}
	if err := validateStartRun(input); err != nil {
		return Run{}, false, err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return Run{}, false, fmt.Errorf("start analysis run transaction: %w", err)
	}
	defer tx.Rollback()

	var existing Run
	err = tx.QueryRow(`SELECT id, request_signature, goal, scope_json, source_signature, plan_version, status
		FROM analysis_runs WHERE request_signature = ?`, input.RequestSignature).Scan(
		&existing.ID, &existing.RequestSignature, &existing.Goal, &existing.ScopeJSON, &existing.SourceSignature, &existing.PlanVersion, &existing.Status,
	)
	if err == nil {
		if existing.Goal != input.Goal || existing.ScopeJSON != input.ScopeJSON || existing.SourceSignature != input.SourceSignature || existing.PlanVersion != input.PlanVersion {
			return Run{}, false, fmt.Errorf("start analysis run: %w", ErrSignatureConflict)
		}
		if err := tx.Commit(); err != nil {
			return Run{}, false, fmt.Errorf("commit existing analysis run: %w", err)
		}
		return existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Run{}, false, fmt.Errorf("find analysis run: %w", err)
	}

	run := Run{
		ID:               ids.NewCompileRunID(),
		RequestSignature: input.RequestSignature,
		Goal:             input.Goal,
		ScopeJSON:        input.ScopeJSON,
		SourceSignature:  input.SourceSignature,
		PlanVersion:      input.PlanVersion,
		Status:           RunStatusReady,
	}
	if len(input.Tasks) == 0 {
		run.Status = RunStatusCompleted
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.Exec(`INSERT INTO analysis_runs
		(id, request_signature, goal, scope_json, source_signature, plan_version, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		run.ID, run.RequestSignature, run.Goal, run.ScopeJSON, run.SourceSignature, run.PlanVersion, run.Status, now, now,
	); err != nil {
		return Run{}, false, fmt.Errorf("insert analysis run: %w", err)
	}
	for ordinal, definition := range input.Tasks {
		if _, err := tx.Exec(`INSERT INTO analysis_tasks
			(id, run_id, ordinal, task_signature, instruction, contract_json, status, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			ids.NewTaskID(), run.ID, ordinal+1, definition.Signature, definition.Instruction, definition.ContractJSON, RunStatusReady, now, now,
		); err != nil {
			return Run{}, false, fmt.Errorf("insert analysis task %d: %w", ordinal+1, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return Run{}, false, fmt.Errorf("commit analysis run: %w", err)
	}
	return run, true, nil
}

// NextTask returns an already-issued task, or issues the next ready task in
// ordinal order. A run has at most one issued task at a time.
func (r *Repository) NextTask(runID string) (*Task, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("start next-task transaction: %w", err)
	}
	defer tx.Rollback()
	run, err := readRun(tx, runID)
	if err != nil {
		return nil, err
	}
	if run.Status == RunStatusCancelled || run.Status == RunStatusCompleted {
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit completed analysis run read: %w", err)
		}
		return nil, nil
	}

	task, found, err := readTask(tx, run, RunStatusIssued)
	if err != nil {
		return nil, err
	}
	if found {
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit issued analysis task read: %w", err)
		}
		return &task, nil
	}
	task, found, err = readTask(tx, run, RunStatusReady)
	if err != nil {
		return nil, err
	}
	if !found {
		if _, err := tx.Exec(`UPDATE analysis_runs SET status = ?, updated_at = ? WHERE id = ?`, RunStatusCompleted, nowUTC(), runID); err != nil {
			return nil, fmt.Errorf("complete analysis run with no ready task: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit completed analysis run: %w", err)
		}
		return nil, nil
	}
	if _, err := tx.Exec(`UPDATE analysis_tasks SET status = ?, issued_at = ?, updated_at = ? WHERE id = ? AND status = ?`, RunStatusIssued, nowUTC(), nowUTC(), task.ID, RunStatusReady); err != nil {
		return nil, fmt.Errorf("issue analysis task: %w", err)
	}
	if _, err := tx.Exec(`UPDATE analysis_runs SET status = ?, updated_at = ? WHERE id = ?`, RunStatusIssued, nowUTC(), runID); err != nil {
		return nil, fmt.Errorf("mark analysis run issued: %w", err)
	}
	task.Status = RunStatusIssued
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit issued analysis task: %w", err)
	}
	return &task, nil
}

// Submit records one validated host-agent payload. The caller supplies a
// stable submission signature so retries cannot produce duplicate results.
func (r *Repository) Submit(taskID, submissionSignature, payloadJSON string) error {
	if strings.TrimSpace(submissionSignature) == "" {
		return errors.New("submit analysis task: submission signature is required")
	}
	if err := validateSubmission(payloadJSON); err != nil {
		return err
	}
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("start task submission transaction: %w", err)
	}
	defer tx.Rollback()

	var existingPayload string
	err = tx.QueryRow(`SELECT payload_json FROM task_submissions WHERE task_id = ? AND submission_signature = ?`, taskID, submissionSignature).Scan(&existingPayload)
	if err == nil {
		if existingPayload != payloadJSON {
			return fmt.Errorf("submit analysis task: %w", ErrSignatureConflict)
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read existing task submission: %w", err)
	}

	var runID, taskStatus string
	err = tx.QueryRow(`SELECT run_id, status FROM analysis_tasks WHERE id = ?`, taskID).Scan(&runID, &taskStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("submit analysis task %q: %w", taskID, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("read analysis task for submission: %w", err)
	}
	if taskStatus != RunStatusIssued {
		return fmt.Errorf("submit analysis task %q from %s: %w", taskID, taskStatus, ErrInvalidState)
	}
	now := nowUTC()
	if _, err := tx.Exec(`INSERT INTO task_submissions(task_id, submission_signature, payload_json, submitted_at) VALUES (?, ?, ?, ?)`, taskID, submissionSignature, payloadJSON, now); err != nil {
		return fmt.Errorf("record task submission: %w", err)
	}
	if _, err := tx.Exec(`UPDATE analysis_tasks SET status = ?, completed_at = ?, updated_at = ? WHERE id = ?`, RunStatusCompleted, now, now, taskID); err != nil {
		return fmt.Errorf("complete analysis task: %w", err)
	}
	var remaining int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM analysis_tasks WHERE run_id = ? AND status NOT IN (?, ?)`, runID, RunStatusCompleted, RunStatusCancelled).Scan(&remaining); err != nil {
		return fmt.Errorf("count unfinished analysis tasks: %w", err)
	}
	runStatus := RunStatusReady
	if remaining == 0 {
		runStatus = RunStatusCompleted
	}
	if _, err := tx.Exec(`UPDATE analysis_runs SET status = ?, updated_at = ? WHERE id = ?`, runStatus, now, runID); err != nil {
		return fmt.Errorf("update analysis run after submission: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task submission: %w", err)
	}
	return nil
}

// validateSubmission is intentionally provider-neutral. It validates the
// minimal result envelope that lets Story distinguish a supported claim from
// ambiguity or missing evidence without treating a host model's confidence as
// calibrated truth. Task-specific payload fields may be added alongside it.
func validateSubmission(payloadJSON string) error {
	var payload struct {
		Outcome   string `json:"outcome"`
		Citations []struct {
			ParagraphID         string `json:"paragraph_id"`
			ParagraphRevisionID string `json:"paragraph_revision_id"`
		} `json:"citations"`
	}
	if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
		return errors.New("submit analysis task: payload must be a JSON object")
	}
	switch payload.Outcome {
	case "supported", "unsupported", "ambiguous", "insufficient_evidence":
	default:
		return errors.New("submit analysis task: outcome must be supported, unsupported, ambiguous, or insufficient_evidence")
	}
	seen := make(map[string]struct{}, len(payload.Citations))
	for _, citation := range payload.Citations {
		if strings.TrimSpace(citation.ParagraphID) == "" {
			return errors.New("submit analysis task: citations require paragraph_id")
		}
		if _, duplicate := seen[citation.ParagraphID]; duplicate {
			return fmt.Errorf("submit analysis task: duplicate paragraph citation %q", citation.ParagraphID)
		}
		seen[citation.ParagraphID] = struct{}{}
	}
	if payload.Outcome == "supported" && len(payload.Citations) == 0 {
		return errors.New("submit analysis task: supported results require manuscript citations")
	}
	return nil
}

// Status returns a compact, non-mutating status view for a run.
func (r *Repository) Status(runID string) (Status, error) {
	run, err := readRun(r.db, runID)
	if err != nil {
		return Status{}, err
	}
	status := Status{Run: run}
	rows, err := r.db.Query(`SELECT status, COUNT(*) FROM analysis_tasks WHERE run_id = ? GROUP BY status`, runID)
	if err != nil {
		return Status{}, fmt.Errorf("read analysis task counts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var count int
		if err := rows.Scan(&state, &count); err != nil {
			return Status{}, fmt.Errorf("read analysis task counts: %w", err)
		}
		switch state {
		case RunStatusReady:
			status.TaskCounts.Ready = count
		case RunStatusIssued:
			status.TaskCounts.Issued = count
		case RunStatusCompleted:
			status.TaskCounts.Completed = count
		case RunStatusCancelled:
			status.TaskCounts.Cancelled = count
		}
	}
	if err := rows.Err(); err != nil {
		return Status{}, fmt.Errorf("read analysis task counts: %w", err)
	}
	return status, nil
}

// Cancel marks a non-completed run and any unfinished tasks as cancelled.
// It is idempotent for an already cancelled run.
func (r *Repository) Cancel(runID string) error {
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("start analysis cancellation transaction: %w", err)
	}
	defer tx.Rollback()
	run, err := readRun(tx, runID)
	if err != nil {
		return err
	}
	if run.Status == RunStatusCompleted {
		return fmt.Errorf("cancel analysis run %q: %w", runID, ErrInvalidState)
	}
	now := nowUTC()
	if _, err := tx.Exec(`UPDATE analysis_tasks SET status = ?, updated_at = ? WHERE run_id = ? AND status IN (?, ?)`, RunStatusCancelled, now, runID, RunStatusReady, RunStatusIssued); err != nil {
		return fmt.Errorf("cancel unfinished analysis tasks: %w", err)
	}
	if _, err := tx.Exec(`UPDATE analysis_runs SET status = ?, updated_at = ? WHERE id = ?`, RunStatusCancelled, now, runID); err != nil {
		return fmt.Errorf("cancel analysis run: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit analysis cancellation: %w", err)
	}
	return nil
}

type queryer interface {
	QueryRow(query string, args ...any) *sql.Row
}

func readRun(q queryer, runID string) (Run, error) {
	var run Run
	err := q.QueryRow(`SELECT id, request_signature, goal, scope_json, source_signature, plan_version, status FROM analysis_runs WHERE id = ?`, runID).Scan(
		&run.ID, &run.RequestSignature, &run.Goal, &run.ScopeJSON, &run.SourceSignature, &run.PlanVersion, &run.Status,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, fmt.Errorf("analysis run %q: %w", runID, ErrNotFound)
	}
	if err != nil {
		return Run{}, fmt.Errorf("read analysis run %q: %w", runID, err)
	}
	return run, nil
}

func readTask(tx *sql.Tx, run Run, state string) (Task, bool, error) {
	var task Task
	err := tx.QueryRow(`SELECT id, run_id, ordinal, task_signature, instruction, contract_json, status FROM analysis_tasks WHERE run_id = ? AND status = ? ORDER BY ordinal LIMIT 1`, run.ID, state).Scan(
		&task.ID, &task.RunID, &task.Ordinal, &task.Signature, &task.Instruction, &task.ContractJSON, &task.Status,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, false, nil
	}
	if err != nil {
		return Task{}, false, fmt.Errorf("read %s analysis task: %w", state, err)
	}
	task.SourceSignature = run.SourceSignature
	return task, true, nil
}

func validateStartRun(input StartRunInput) error {
	if strings.TrimSpace(input.RequestSignature) == "" || strings.TrimSpace(input.Goal) == "" || strings.TrimSpace(input.SourceSignature) == "" {
		return errors.New("start analysis run: request signature, goal, and source signature are required")
	}
	if !json.Valid([]byte(input.ScopeJSON)) {
		return errors.New("start analysis run: scope must be valid JSON")
	}
	if strings.TrimSpace(input.PlanVersion) == "" {
		return errors.New("start analysis run: plan version is required")
	}
	seen := make(map[string]struct{}, len(input.Tasks))
	for ordinal, task := range input.Tasks {
		if strings.TrimSpace(task.Signature) == "" || strings.TrimSpace(task.Instruction) == "" {
			return fmt.Errorf("start analysis run: task %d requires signature and instruction", ordinal+1)
		}
		if task.ContractJSON != "" && !json.Valid([]byte(task.ContractJSON)) {
			return fmt.Errorf("start analysis run: task %d contract must be valid JSON", ordinal+1)
		}
		if _, duplicate := seen[task.Signature]; duplicate {
			return fmt.Errorf("start analysis run: duplicate task signature %q", task.Signature)
		}
		seen[task.Signature] = struct{}{}
	}
	return nil
}

func nowUTC() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (r *Repository) migrate() error {
	if _, err := r.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("initialize durable schema migrations: %w", err)
	}
	var newest sql.NullInt64
	if err := r.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&newest); err != nil {
		return fmt.Errorf("read durable schema version: %w", err)
	}
	if newest.Valid && newest.Int64 > CurrentSchemaVersion {
		return fmt.Errorf("durable schema version %d: %w", newest.Int64, ErrUnsupportedSchema)
	}

	for _, migration := range migrations {
		var applied int
		if err := r.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, migration.version).Scan(&applied); err != nil {
			return fmt.Errorf("read durable schema migration %d: %w", migration.version, err)
		}
		if applied != 0 {
			continue
		}
		tx, err := r.db.Begin()
		if err != nil {
			return fmt.Errorf("start durable schema migration %d: %w", migration.version, err)
		}
		if _, err := tx.Exec(migration.up); err != nil {
			tx.Rollback()
			return fmt.Errorf("apply durable schema migration %d: %w", migration.version, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`, migration.version, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			tx.Rollback()
			return fmt.Errorf("record durable schema migration %d: %w", migration.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit durable schema migration %d: %w", migration.version, err)
		}
	}
	return nil
}

func (r *Repository) recordProjectMetadata(metadata ProjectMetadata) error {
	current, err := r.Metadata()
	if err != nil && !errors.Is(err, ErrNotInitialized) {
		return err
	}
	if current.ProjectID != "" {
		if current != metadata {
			return fmt.Errorf("durable manuscript repository belongs to project %q, not %q", current.ProjectID, metadata.ProjectID)
		}
		return nil
	}
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("start durable project metadata: %w", err)
	}
	for key, value := range map[string]string{
		"project_id":     metadata.ProjectID,
		"storage_format": metadata.StorageFormat,
	} {
		if _, err := tx.Exec(`INSERT INTO project_metadata(key, value) VALUES (?, ?)`, key, value); err != nil {
			tx.Rollback()
			return fmt.Errorf("record durable project metadata: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit durable project metadata: %w", err)
	}
	return nil
}

type migration struct {
	version int
	up      string
}

var migrations = []migration{{
	version: 1,
	up: `
CREATE TABLE project_metadata (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
CREATE TABLE source_revisions (
    id                   TEXT PRIMARY KEY,
    source_key           TEXT NOT NULL,
    source_path          TEXT NOT NULL,
    source_bytes         BLOB NOT NULL,
    byte_hash            TEXT NOT NULL,
    normalized_text_hash TEXT NOT NULL,
    parse_policy_version TEXT NOT NULL,
    parent_revision_id   TEXT REFERENCES source_revisions(id),
    created_at           TEXT NOT NULL
);
CREATE INDEX source_revisions_source_key ON source_revisions(source_key, created_at);
CREATE TABLE chapters (
    id         TEXT PRIMARY KEY,
    created_at TEXT NOT NULL,
    retired_at TEXT
);
CREATE TABLE chapter_revisions (
    id                 TEXT PRIMARY KEY,
    chapter_id         TEXT NOT NULL REFERENCES chapters(id),
    source_revision_id TEXT NOT NULL REFERENCES source_revisions(id),
    ordinal            INTEGER NOT NULL,
    title              TEXT NOT NULL,
    file               TEXT NOT NULL,
    source_key         TEXT NOT NULL,
    created_at         TEXT NOT NULL,
    UNIQUE(source_revision_id, chapter_id),
    UNIQUE(source_revision_id, ordinal)
);
CREATE INDEX chapter_revisions_chapter ON chapter_revisions(chapter_id, created_at);
CREATE TABLE paragraphs (
    id         TEXT PRIMARY KEY,
    created_at TEXT NOT NULL,
    retired_at TEXT
);
CREATE TABLE paragraph_revisions (
    id           TEXT PRIMARY KEY,
    paragraph_id TEXT NOT NULL REFERENCES paragraphs(id),
    text         TEXT NOT NULL,
    text_hash    TEXT NOT NULL,
    block_type   TEXT NOT NULL,
    created_at   TEXT NOT NULL
);
CREATE INDEX paragraph_revisions_paragraph ON paragraph_revisions(paragraph_id, created_at);
CREATE TABLE block_occurrences (
    source_revision_id    TEXT NOT NULL REFERENCES source_revisions(id),
    chapter_id            TEXT NOT NULL REFERENCES chapters(id),
    ordinal               INTEGER NOT NULL,
    block_type            TEXT NOT NULL,
    paragraph_id          TEXT REFERENCES paragraphs(id),
    paragraph_revision_id TEXT REFERENCES paragraph_revisions(id),
    byte_start            INTEGER NOT NULL,
    byte_end              INTEGER NOT NULL,
    line_start            INTEGER NOT NULL,
    line_end              INTEGER NOT NULL,
    PRIMARY KEY (source_revision_id, chapter_id, ordinal),
    CHECK ((paragraph_id IS NULL AND paragraph_revision_id IS NULL) OR
           (paragraph_id IS NOT NULL AND paragraph_revision_id IS NOT NULL))
);
CREATE INDEX block_occurrences_paragraph ON block_occurrences(paragraph_id, source_revision_id);
`,
}, {
	version: 2,
	up: `
CREATE TABLE analysis_runs (
    id                TEXT PRIMARY KEY,
    request_signature TEXT NOT NULL UNIQUE,
    goal              TEXT NOT NULL,
    scope_json        TEXT NOT NULL,
    source_signature  TEXT NOT NULL,
    status            TEXT NOT NULL CHECK (status IN ('ready', 'issued', 'completed', 'cancelled')),
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL
);
CREATE TABLE analysis_tasks (
    id             TEXT PRIMARY KEY,
    run_id         TEXT NOT NULL REFERENCES analysis_runs(id),
    ordinal        INTEGER NOT NULL,
    task_signature TEXT NOT NULL,
    instruction    TEXT NOT NULL,
    status         TEXT NOT NULL CHECK (status IN ('ready', 'issued', 'completed', 'cancelled')),
    created_at     TEXT NOT NULL,
    updated_at     TEXT NOT NULL,
    issued_at      TEXT,
    completed_at   TEXT,
    UNIQUE(run_id, ordinal),
    UNIQUE(run_id, task_signature)
);
CREATE INDEX analysis_tasks_run_state ON analysis_tasks(run_id, status, ordinal);
CREATE TABLE task_submissions (
    task_id              TEXT NOT NULL REFERENCES analysis_tasks(id),
    submission_signature TEXT NOT NULL,
    payload_json         TEXT NOT NULL,
    submitted_at         TEXT NOT NULL,
    PRIMARY KEY (task_id, submission_signature)
);
`,
}, {
	version: 3,
	up:      `ALTER TABLE block_occurrences ADD COLUMN text TEXT NOT NULL DEFAULT '';`,
}, {
	version: 4,
	up: `
CREATE TABLE sync_runs (
    id                      TEXT PRIMARY KEY,
    input_signature         TEXT NOT NULL UNIQUE,
    matching_policy_version TEXT NOT NULL,
    status                  TEXT NOT NULL CHECK (status IN ('prepared', 'committed')),
    summary_json            TEXT NOT NULL,
    created_at              TEXT NOT NULL,
    committed_at            TEXT
);
CREATE TABLE sync_run_chapters (
    sync_run_id        TEXT NOT NULL REFERENCES sync_runs(id),
    chapter_id         TEXT NOT NULL REFERENCES chapters(id),
    source_revision_id TEXT NOT NULL REFERENCES source_revisions(id),
    PRIMARY KEY (sync_run_id, chapter_id)
);
CREATE INDEX sync_runs_current ON sync_runs(status, committed_at);
`,
}, {
	version: 5,
	up: `
ALTER TABLE analysis_runs ADD COLUMN plan_version TEXT NOT NULL DEFAULT 'legacy-generic-v1';
ALTER TABLE analysis_tasks ADD COLUMN contract_json TEXT NOT NULL DEFAULT '';
`,
}, {
	version: 6,
	up: `
ALTER TABLE sync_runs ADD COLUMN content_signature TEXT NOT NULL DEFAULT '';
UPDATE sync_runs SET content_signature = input_signature;
`,
}}
