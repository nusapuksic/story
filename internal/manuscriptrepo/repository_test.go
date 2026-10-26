package manuscriptrepo

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestInitializeCreatesDurableSchemaAndMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "story.sqlite")
	repo, err := Initialize(path, ProjectMetadata{ProjectID: "project-1", StorageFormat: "story-durable-v1"})
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	metadata, err := repo.Metadata()
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if metadata != (ProjectMetadata{ProjectID: "project-1", StorageFormat: "story-durable-v1"}) {
		t.Fatalf("Metadata = %#v", metadata)
	}
	for _, table := range []string{"schema_migrations", "project_metadata", "source_revisions", "chapters", "chapter_revisions", "paragraphs", "paragraph_revisions", "block_occurrences", "analysis_runs", "analysis_tasks", "task_submissions"} {
		if !tableExists(t, repo.db, table) {
			t.Errorf("missing durable table %q", table)
		}
	}
	var version int
	if err := repo.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("read schema version: %v", err)
	}
	if version != CurrentSchemaVersion {
		t.Errorf("schema version = %d, want %d", version, CurrentSchemaVersion)
	}
	if err := repo.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer reopened.Close()
	if got, err := reopened.Metadata(); err != nil || got != metadata {
		t.Fatalf("reopened Metadata = %#v, %v", got, err)
	}
}

func TestDurableSchemaEnforcesRevisionOwnership(t *testing.T) {
	repo, err := Initialize(filepath.Join(t.TempDir(), "story.sqlite"), ProjectMetadata{ProjectID: "project-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	if _, err := repo.db.Exec(`INSERT INTO paragraph_revisions(id, paragraph_id, text, text_hash, block_type, created_at) VALUES ('pr-1', 'missing', 'text', 'hash', 'paragraph', 'now')`); err == nil {
		t.Fatal("paragraph revision without a paragraph unexpectedly succeeded")
	}
	if _, err := repo.db.Exec(`INSERT INTO block_occurrences(source_revision_id, chapter_id, ordinal, block_type, byte_start, byte_end, line_start, line_end) VALUES ('missing', 'chapter-missing', 1, 'heading', 0, 1, 1, 1)`); err == nil {
		t.Fatal("block occurrence without source and chapter unexpectedly succeeded")
	}
}

func TestOpenRejectsNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "story.sqlite")
	repo, err := Initialize(path, ProjectMetadata{ProjectID: "project-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (?, 'now')`, CurrentSchemaVersion+1); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = Open(path)
	if !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("Open error = %v, want ErrUnsupportedSchema", err)
	}
}

func TestAnalysisRunTaskLifecycleIsSequentialAndIdempotent(t *testing.T) {
	repo, err := Initialize(filepath.Join(t.TempDir(), "story.sqlite"), ProjectMetadata{ProjectID: "project-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	input := StartRunInput{
		RequestSignature: "plan:scene-analysis:source-1",
		Goal:             "scene-analysis",
		ScopeJSON:        `{"chapters":["ch-0001"]}`,
		SourceSignature:  "source-1",
		Tasks: []TaskDefinition{
			{Signature: "task:boundaries", Instruction: "Propose scene boundaries."},
			{Signature: "task:cards", Instruction: "Draft scene cards."},
		},
	}
	run, created, err := repo.StartRun(input)
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if !created || run.Status != RunStatusReady {
		t.Fatalf("StartRun = %#v, created=%v", run, created)
	}
	retry, created, err := repo.StartRun(input)
	if err != nil || created || retry.ID != run.ID {
		t.Fatalf("idempotent StartRun = %#v, created=%v, err=%v", retry, created, err)
	}

	first, err := repo.NextTask(run.ID)
	if err != nil || first == nil {
		t.Fatalf("first NextTask = %#v, %v", first, err)
	}
	if first.Ordinal != 1 || first.Status != RunStatusIssued || first.SourceSignature != input.SourceSignature {
		t.Fatalf("first task = %#v", first)
	}
	again, err := repo.NextTask(run.ID)
	if err != nil || again == nil || again.ID != first.ID {
		t.Fatalf("repeated NextTask = %#v, %v", again, err)
	}
	if err := repo.Submit(first.ID, "submission:boundaries", `{"outcome":"ambiguous","breaks":[]}`); err != nil {
		t.Fatalf("Submit first task: %v", err)
	}
	if err := repo.Submit(first.ID, "submission:boundaries", `{"outcome":"ambiguous","breaks":[]}`); err != nil {
		t.Fatalf("idempotent Submit first task: %v", err)
	}

	status, err := repo.Status(run.ID)
	if err != nil {
		t.Fatalf("Status after first submission: %v", err)
	}
	if status.Run.Status != RunStatusReady || status.TaskCounts != (TaskCounts{Ready: 1, Completed: 1}) {
		t.Fatalf("Status after first submission = %#v", status)
	}
	second, err := repo.NextTask(run.ID)
	if err != nil || second == nil || second.Ordinal != 2 {
		t.Fatalf("second NextTask = %#v, %v", second, err)
	}
	if err := repo.Submit(second.ID, "submission:cards", `{"outcome":"ambiguous","cards":[]}`); err != nil {
		t.Fatalf("Submit second task: %v", err)
	}
	if next, err := repo.NextTask(run.ID); err != nil || next != nil {
		t.Fatalf("NextTask after completion = %#v, %v", next, err)
	}
	status, err = repo.Status(run.ID)
	if err != nil || status.Run.Status != RunStatusCompleted || status.TaskCounts != (TaskCounts{Completed: 2}) {
		t.Fatalf("completed Status = %#v, %v", status, err)
	}
}

func TestAnalysisRunCancellationAndSubmissionValidation(t *testing.T) {
	repo, err := Initialize(filepath.Join(t.TempDir(), "story.sqlite"), ProjectMetadata{ProjectID: "project-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	run, _, err := repo.StartRun(StartRunInput{
		RequestSignature: "plan:cancel",
		Goal:             "semantic-review",
		ScopeJSON:        `{}`,
		SourceSignature:  "source-1",
		Tasks:            []TaskDefinition{{Signature: "task:review", Instruction: "Review the evidence."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := repo.NextTask(run.ID)
	if err != nil || task == nil {
		t.Fatalf("NextTask = %#v, %v", task, err)
	}
	if err := repo.Submit(task.ID, "bad-payload", `not-json`); err == nil {
		t.Fatal("invalid JSON submission unexpectedly succeeded")
	}
	if err := repo.Cancel(run.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := repo.Cancel(run.ID); err != nil {
		t.Fatalf("idempotent Cancel: %v", err)
	}
	if next, err := repo.NextTask(run.ID); err != nil || next != nil {
		t.Fatalf("NextTask after cancellation = %#v, %v", next, err)
	}
	status, err := repo.Status(run.ID)
	if err != nil || status.Run.Status != RunStatusCancelled || status.TaskCounts != (TaskCounts{Cancelled: 1}) {
		t.Fatalf("cancelled Status = %#v, %v", status, err)
	}
}

func TestAnalysisSubmitRequiresEvidenceForSupportedOutcome(t *testing.T) {
	repo, err := Initialize(filepath.Join(t.TempDir(), "story.sqlite"), ProjectMetadata{ProjectID: "project-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	run, _, err := repo.StartRun(StartRunInput{RequestSignature: "request-supported", Goal: "scene-analysis", ScopeJSON: `{}`, SourceSignature: "source", Tasks: []TaskDefinition{{Signature: "task-supported", Instruction: "analyze"}}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := repo.NextTask(run.ID)
	if err != nil || task == nil {
		t.Fatalf("NextTask = %#v, %v", task, err)
	}
	if err := repo.Submit(task.ID, "missing-citation", `{"outcome":"supported"}`); err == nil {
		t.Fatal("supported result without evidence was accepted")
	}
	if err := repo.Submit(task.ID, "cited", `{"outcome":"supported","citations":[{"paragraph_id":"p-1","paragraph_revision_id":"pr-1"}]}`); err != nil {
		t.Fatalf("supported cited result rejected: %v", err)
	}
}

func tableExists(t *testing.T, db *sql.DB, table string) bool {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil {
		t.Fatalf("inspect schema: %v", err)
	}
	return count == 1
}
