package analysis

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
	"github.com/nusapuksic/story/internal/syncmanuscript"
)

func TestBoundSceneStartKeepsIssuedEvidenceAfterSync(t *testing.T) {
	p, chapters := inputProject(t)
	service := New(p)
	request := Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"}
	ctx := context.Background()
	plan, token, err := service.Preview(ctx, request)
	if err != nil || len(plan.Tasks) != 1 || token == "" {
		t.Fatalf("preview = %+v, %q, %v", plan, token, err)
	}
	forced := request
	forced.Force = true
	if _, err := service.StartBound(ctx, forced, token, nil); !errors.Is(err, ErrStalePlan) {
		t.Fatalf("changed force intent: %v", err)
	}
	preflight := errors.New("test evidence does not fit")
	if _, err := service.StartBound(ctx, request, token, func(ref manuscriptrepo.ParagraphReference) error {
		if ref.Text != chapters[0].Blocks[0].Text {
			t.Fatalf("unexpected exact evidence: %+v", ref)
		}
		return preflight
	}); !errors.Is(err, preflight) {
		t.Fatalf("evidence preflight error = %v", err)
	}
	unlock, err := reviewlog.LockProject(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	_, startErr := service.StartBound(wait, request, token, nil)
	cancel()
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(startErr, context.DeadlineExceeded) {
		t.Fatalf("start during cancelled lock wait: %v", startErr)
	}
	db, err := sql.Open("sqlite", p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM analysis_runs`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rejected start created runs: %d, %v", count, err)
	}
	started, err := service.StartBound(ctx, request, token, nil)
	if err != nil || started.NextTask == nil {
		t.Fatalf("bound start did not issue a task: %+v, %v", started, err)
	}
	issued, err := service.ReadIssuedTask(ctx, started.NextTask.ID)
	if err != nil || len(issued.Evidence) == 0 || issued.Evidence[0].Text != chapters[0].Blocks[0].Text {
		t.Fatalf("issued evidence = %+v, %v", issued, err)
	}
	chapters[0].Blocks[0].Text = "Mara changes her mind."
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapters[0]); err != nil {
		t.Fatal(err)
	}
	syncPlan, err := syncmanuscript.BuildPlan(p)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := syncmanuscript.Commit(p, syncPlan); err != nil || !result.Committed {
		t.Fatalf("synchronizing edited chapter = %+v, %v", result, err)
	}
	if _, err := service.StartBound(ctx, request, token, nil); !errors.Is(err, ErrStalePlan) {
		t.Fatalf("old plan after sync: %v", err)
	}
	historical, err := service.ReadIssuedTask(ctx, issued.TaskID)
	if err != nil || len(historical.Evidence) == 0 || historical.Evidence[0] != issued.Evidence[0] || historical.Signature != issued.Signature {
		t.Fatalf("post-sync historical evidence = %+v, %v", historical, err)
	}
}

func TestBoundPreviewAndStartLeavePendingPublicationForResume(t *testing.T) {
	p, _ := inputProject(t)
	service := New(p)
	request := Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"}
	ctx := context.Background()
	_, token, err := service.Preview(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	started := startServiceTask(t, service, request)
	injected := errors.New("interrupted after publishing the candidate")
	service.afterPublication = func(candidate.Record) error { return injected }
	if err := service.SubmitContext(ctx, started.NextTask.ID, "published", servicePayload(t, *started.NextTask.Contract)); !errors.Is(err, injected) {
		t.Fatalf("injected publication interruption: %v", err)
	}
	_, _, previewErr := service.Preview(ctx, request)
	_, startErr := service.StartBound(ctx, request, token, nil)
	for _, err := range []error{previewErr, startErr} {
		var pending *PendingPublicationsError
		if !errors.As(err, &pending) || !errors.Is(err, ErrOperationIncomplete) || len(pending.RunIDs) != 1 || pending.RunIDs[0] != started.Run.ID {
			t.Fatalf("expected the pending run reference, got %v", err)
		}
	}
	status, err := service.Status(started.Run.ID)
	if err != nil || status.TaskCounts.Issued != 1 || status.TaskCounts.Completed != 0 {
		t.Fatalf("bound operation replayed pending publication: %+v, %v", status, err)
	}
	if next, err := service.NextContext(ctx, started.Run.ID); err != nil || next != nil {
		t.Fatalf("explicit resume = %+v, %v", next, err)
	}
	if plan, _, err := service.Preview(ctx, request); err != nil || len(plan.Tasks) != 0 {
		t.Fatalf("preview after resume = %+v, %v", plan, err)
	}
}
