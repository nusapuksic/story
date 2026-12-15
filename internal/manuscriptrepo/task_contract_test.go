package manuscriptrepo

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestMigrationPreservesIssuedLegacyTask(t *testing.T) {
	path := filepath.Join(t.TempDir(), "story.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations {
		if migration.version >= 5 {
			break
		}
		if _, err := db.Exec(migration.up); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (?, 'now')`, migration.version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO project_metadata VALUES ('project_id', 'project'), ('storage_format', 'story-durable-v1');
		INSERT INTO analysis_runs(id,request_signature,goal,scope_json,source_signature,status,created_at,updated_at) VALUES ('run','request','scene-analysis','{}','source','issued','now','now');
		INSERT INTO analysis_tasks(id,run_id,ordinal,task_signature,instruction,status,created_at,updated_at,issued_at) VALUES ('task','run',1,'signature','legacy instruction','issued','now','now','now');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	repo, err := Upgrade(path)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	status, err := repo.Status("run")
	if err != nil || status.Run.PlanVersion != LegacyPlanVersion || status.Run.Status != RunStatusIssued {
		t.Fatalf("migrated run: %#v %v", status, err)
	}
	task, err := repo.NextTask("run")
	if err != nil || task == nil || task.ID != "task" || task.ContractJSON != "" || task.Signature != "signature" {
		t.Fatalf("migrated task: %#v %v", task, err)
	}
	if err := repo.Submit("task", "submission", `{"outcome":"ambiguous"}`); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareTaskFreezesContractBeforeIssueAndResultsRemainInspectable(t *testing.T) {
	repo, err := Initialize(filepath.Join(t.TempDir(), "story.sqlite"), ProjectMetadata{ProjectID: "project"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	input := StartRunInput{RequestSignature: "request", Goal: "scene-analysis", ScopeJSON: `{}`, SourceSignature: "source", PlanVersion: "analysis-plan-v1", Tasks: []TaskDefinition{{Signature: "planned", Instruction: "planned", ContractJSON: `{"version":"task-v1"}`}}}
	run, _, err := repo.StartRun(input)
	if err != nil {
		t.Fatal(err)
	}
	input.PlanVersion = "other-plan"
	if _, _, err := repo.StartRun(input); !errors.Is(err, ErrSignatureConflict) {
		t.Fatalf("plan version conflict: %v", err)
	}
	tasks, err := repo.Tasks(run.ID)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("Tasks: %#v %v", tasks, err)
	}
	task := tasks[0]
	if task.ContractJSON != `{"version":"task-v1"}` {
		t.Fatalf("lost planned contract: %#v", task)
	}
	if err := repo.PrepareTask(task.ID, "wrong", "issued", "actual instruction", `{}`); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("CAS mismatch: %v", err)
	}
	if err := repo.PrepareTask(task.ID, "planned", "issued", "actual instruction", "invalid"); err == nil {
		t.Fatal("accepted malformed contract")
	}
	if err := repo.PrepareTask(task.ID, "planned", "issued", "actual instruction", `{"version":"task-v1","dependency":"completed-output"}`); err != nil {
		t.Fatal(err)
	}
	issued, err := repo.NextTask(run.ID)
	if err != nil || issued == nil || issued.Signature != "issued" || issued.Instruction != "actual instruction" {
		t.Fatalf("issued: %#v %v", issued, err)
	}
	if err := repo.PrepareTask(task.ID, "issued", "rewritten", "new", `{}`); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("issued task rewritten: %v", err)
	}
	payload := `{"outcome":"ambiguous"}`
	if err := repo.Submit(task.ID, "key", payload); err != nil {
		t.Fatal(err)
	}
	if err := repo.Submit(task.ID, "key", payload); err != nil {
		t.Fatal(err)
	}
	if err := repo.Submit(task.ID, "key", `{"outcome":"unsupported"}`); !errors.Is(err, ErrSignatureConflict) {
		t.Fatalf("payload conflict: %v", err)
	}
	stored, found, err := repo.TaskSubmission(task.ID, "key")
	if err != nil || !found || stored != payload {
		t.Fatalf("lookup: %q %v %v", stored, found, err)
	}
	if _, found, err := repo.TaskSubmission(task.ID, "missing"); err != nil || found {
		t.Fatalf("missing lookup: %v %v", found, err)
	}
	results, err := repo.CompletedTaskResults()
	if err != nil || len(results) != 1 || results[0].Task.ContractJSON != issued.ContractJSON || results[0].SubmissionSignature != "key" || results[0].PayloadJSON != payload {
		t.Fatalf("results: %#v %v", results, err)
	}
	if _, err := repo.Tasks("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing run: %v", err)
	}
}

func TestCompletedTaskResultsFollowPublicationRatherThanRunCreation(t *testing.T) {
	repo, err := Initialize(filepath.Join(t.TempDir(), "story.sqlite"), ProjectMetadata{ProjectID: "project"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	tasks := []*Task{}
	for _, name := range []string{"created-first", "created-second"} {
		run, _, err := repo.StartRun(StartRunInput{RequestSignature: name, Goal: "scene-analysis", ScopeJSON: `{}`, SourceSignature: "source", Tasks: []TaskDefinition{{Signature: name, Instruction: "work"}}})
		if err != nil {
			t.Fatal(err)
		}
		task, err := repo.NextTask(run.ID)
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, task)
	}
	for _, index := range []int{1, 0} {
		if err := repo.Submit(tasks[index].ID, "key", `{"outcome":"ambiguous"}`); err != nil {
			t.Fatal(err)
		}
	}
	// RFC3339Nano removes trailing zeros: raw lexical ordering incorrectly
	// puts .11Z before .1Z, despite .1Z being the first publication.
	for index, timestamp := range []string{"2026-11-04T12:00:00.11Z", "2026-11-04T12:00:00.1Z"} {
		if _, err := repo.db.Exec(`UPDATE task_submissions SET submitted_at = ? WHERE task_id = ?`, timestamp, tasks[index].ID); err != nil {
			t.Fatal(err)
		}
	}
	results, err := repo.CompletedTaskResults()
	if err != nil || len(results) != 2 || results[0].Task.ID != tasks[1].ID || results[1].Task.ID != tasks[0].ID {
		t.Fatalf("publication order: %#v %v", results, err)
	}
}
