package analysis

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/retrieval"
	"github.com/nusapuksic/story/internal/review"
	"github.com/nusapuksic/story/internal/store"
)

func candidateRecords(t *testing.T, p *project.Project) []candidate.Record {
	t.Helper()
	records, err := candidate.Load(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func candidateForTask(t *testing.T, p *project.Project, taskID string) candidate.Record {
	t.Helper()
	for _, record := range candidateRecords(t, p) {
		if record.TaskID == taskID {
			return record
		}
	}
	t.Fatalf("no canonical candidate for task %s", taskID)
	return candidate.Record{}
}

func chooseCandidate(t *testing.T, p *project.Project, record candidate.Record) candidate.Selection {
	t.Helper()
	records := candidateRecords(t, p)
	selections, err := candidate.LoadSelections(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	effective, revision, ok, err := candidate.EffectiveState(records, selections, record.LogicalKey)
	if err != nil || !ok {
		t.Fatalf("effective candidate: %+v %v %v", effective, ok, err)
	}
	selection, err := New(p).SelectCandidate(record.ID, effective.ID, revision, record.PayloadHash, "explicit author choice in lifecycle test")
	if err != nil {
		t.Fatal(err)
	}
	return selection
}

func finishCandidateRun(t *testing.T, service *Service, started StartResult) []candidate.Record {
	t.Helper()
	result := []candidate.Record{}
	for task := started.NextTask; task != nil; {
		if err := service.Submit(task.ID, "submission-"+task.ID, servicePayload(t, *task.Contract)); err != nil {
			t.Fatalf("submit %s: %v", task.Contract.Kind, err)
		}
		result = append(result, candidateForTask(t, service.Project, task.ID))
		var err error
		task, err = service.Next(started.Run.ID)
		if err != nil {
			t.Fatalf("advance completed publication: %v", err)
		}
	}
	return result
}

func TestCandidateLifecyclePublishesOnceAndPreservesReviewedAlternatives(t *testing.T) {
	p, _ := inputProject(t)
	service := New(p)
	request := Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"}
	first := startServiceTask(t, service, request)
	payload := servicePayload(t, *first.NextTask.Contract)
	if err := service.Submit(first.NextTask.ID, "first", payload); err != nil {
		t.Fatal(err)
	}
	if err := New(p).Submit(first.NextTask.ID, "first", payload); err != nil {
		t.Fatalf("exact retry: %v", err)
	}
	records := candidateRecords(t, p)
	if len(records) != 1 {
		t.Fatalf("retry published %d candidates", len(records))
	}
	a := records[0]
	if a.TaskID != first.NextTask.ID || a.RunID != first.Run.ID || a.ContractVersion != ContractVersion || len(a.Citations) != 1 {
		t.Fatalf("publication lost task envelope: %+v", a)
	}
	canonical, hash, err := candidate.HashPayload(payload)
	if err != nil {
		t.Fatal(err)
	}
	if a.Submission != string(payload) || !bytes.Equal(a.Payload, canonical) || a.PayloadHash != hash {
		t.Fatal("canonical publication lost exact submission or payload hash")
	}
	reviewed, err := review.Open(p).Show("candidate:" + a.ID)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := review.Open(p).Decide(reviewed.Target, "accept", reviewed.BaseHash, reviewed.Revision, "")
	if err != nil || accepted.Status != "accepted" {
		t.Fatalf("candidate review: %+v %v", accepted, err)
	}
	request.Force = true
	refresh := startServiceTask(t, service, request)
	if err := service.Submit(refresh.NextTask.ID, "alternative", safetyResult(t, *refresh.NextTask.Contract, "A deliberate alternative")); err != nil {
		t.Fatal(err)
	}
	records = candidateRecords(t, p)
	if len(records) != 2 {
		t.Fatalf("refresh retained %d candidates", len(records))
	}
	b := candidateForTask(t, p, refresh.NextTask.ID)
	if b.ID == a.ID || b.ParentID != a.ID {
		t.Fatalf("alternative ancestry: %+v", b)
	}
	effective, ok, err := candidate.Effective(records, nil, a.LogicalKey)
	if err != nil || !ok || effective.ID != a.ID {
		t.Fatalf("refresh changed effective proposal: %+v %v %v", effective, ok, err)
	}
	chooseCandidate(t, p, b)
	afterA, err := review.Open(p).Show("candidate:" + a.ID)
	if err != nil || afterA.Status != "accepted" {
		t.Fatalf("selection changed accepted alternative: %+v %v", afterA, err)
	}
	afterB, err := review.Open(p).Show("candidate:" + b.ID)
	if err != nil || afterB.Status != "unreviewed" {
		t.Fatalf("acceptance moved to selected candidate: %+v %v", afterB, err)
	}
}

func TestCandidatePublicationReplaysAcrossArtifactDatabaseBoundary(t *testing.T) {
	for _, replay := range []string{"retry-after-source-edit", "next"} {
		t.Run(replay, func(t *testing.T) {
			p, chapters := inputProject(t)
			service := New(p)
			started := startServiceTask(t, service, Request{Goals: []string{"chapter-summary"}, ChapterID: "ch-0001"})
			task := started.NextTask
			payload := servicePayload(t, *task.Contract)
			injected := errors.New("injected interruption after candidate publication")
			service.afterPublication = func(candidate.Record) error { return injected }
			if err := service.Submit(task.ID, "published", payload); !errors.Is(err, injected) {
				t.Fatalf("injection: %v", err)
			}
			before := candidateRecords(t, p)
			if len(before) != 1 {
				t.Fatalf("canonical publications=%d", len(before))
			}
			status, err := service.Status(started.Run.ID)
			if err != nil || status.TaskCounts.Issued != 1 || status.TaskCounts.Completed != 0 {
				t.Fatalf("crash crossed task completion boundary: %+v %v", status, err)
			}
			if err := store.Rebuild(p); err != nil {
				t.Fatalf("projection rebuild: %v", err)
			}
			if err := New(p).Submit(task.ID, "published", append(append([]byte{}, payload...), ' ')); !errors.Is(err, manuscriptrepo.ErrSignatureConflict) {
				t.Fatalf("different retry payload after publication: %v", err)
			}
			if replay == "retry-after-source-edit" {
				chapters[0].Blocks[0].Text = "Mara changed her mind."
				if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapters[0]); err != nil {
					t.Fatal(err)
				}
				if err := New(p).Submit(task.ID, "published", payload); err != nil {
					t.Fatalf("exact replay revalidated changed prose: %v", err)
				}
			} else {
				next, err := New(p).Next(started.Run.ID)
				if err != nil || next == nil || next.Contract.Kind != "chapter-summary" || len(next.Contract.Dependencies) != 1 || next.Contract.Dependencies[0].CandidateID != before[0].ID {
					t.Fatalf("replay failed to advance published prerequisite: %+v %v", next, err)
				}
			}
			after := candidateRecords(t, p)
			if len(after) != 1 || after[0].ID != before[0].ID || after[0].Submission != before[0].Submission {
				t.Fatal("crash replay duplicated or changed canonical candidate")
			}
			repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
			if err != nil {
				t.Fatal(err)
			}
			defer repo.Close()
			stored, found, err := repo.TaskSubmission(task.ID, "published")
			if err != nil || !found || stored != string(payload) {
				t.Fatalf("canonical publication was not projected: found=%v err=%v", found, err)
			}
		})
	}
}

func TestCandidatePublicationRejectsStaleSourceAndContextBeforeWriting(t *testing.T) {
	for _, authority := range []string{"source", "context"} {
		t.Run(authority, func(t *testing.T) {
			p, chapters := inputProject(t)
			service := New(p)
			started := startServiceTask(t, service, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001", AuthorContext: authority == "context"})
			want := ErrStaleInputs
			if authority == "source" {
				chapters[0].Blocks[0].Text = "Mara stopped."
				if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapters[0]); err != nil {
					t.Fatal(err)
				}
			} else {
				want = ErrStaleContext
				if _, err := authorcontext.Apply(p.Dir, authorcontext.Proposal{Action: "create", Kind: "intent", Text: "Mara hesitates."}, authorcontext.Authorization{Actor: "author", Source: "explicit lifecycle test instruction"}); err != nil {
					t.Fatal(err)
				}
			}
			if err := service.Submit(started.NextTask.ID, "stale", servicePayload(t, *started.NextTask.Contract)); !errors.Is(err, want) {
				t.Fatalf("stale %s: %v", authority, err)
			}
			if records := candidateRecords(t, p); len(records) != 0 {
				t.Fatalf("stale %s published %d artifacts", authority, len(records))
			}
		})
	}
}

func TestCandidateForceUsesOwnPrerequisitesUntilExplicitSelection(t *testing.T) {
	p, _ := inputProject(t)
	service := New(p)
	request := Request{Goals: []string{"chapter-summary"}, ChapterID: "ch-0001"}
	original := finishCandidateRun(t, service, startServiceTask(t, service, request))
	if len(original) != 2 {
		t.Fatalf("original publications=%d", len(original))
	}
	request.Force = true
	refresh := startServiceTask(t, service, request)
	if err := service.Submit(refresh.NextTask.ID, "refreshed-scene", servicePayload(t, *refresh.NextTask.Contract)); err != nil {
		t.Fatal(err)
	}
	newScene := candidateForTask(t, p, refresh.NextTask.ID)
	summary, err := service.Next(refresh.Run.ID)
	if err != nil || summary == nil || summary.Contract.Kind != "chapter-summary" || summary.Contract.Dependencies[0].CandidateID != newScene.ID || newScene.ID == original[0].ID {
		t.Fatalf("refresh did not consume its own alternative: %+v %v", summary, err)
	}
	// Explicitly reaffirming the global scene is meaningful: it ends the
	// running refresh's permission to prefer an unselected local alternative.
	chooseCandidate(t, p, original[0])
	if err := service.Submit(summary.ID, "stale-local-choice", servicePayload(t, *summary.Contract)); !errors.Is(err, ErrStaleInputs) {
		t.Fatalf("explicit selection did not override local refresh preference: %v", err)
	}
}

func TestCandidateSelectionInvalidatesOnlyItsIssuedDependents(t *testing.T) {
	p, _ := inputProject(t)
	service := New(p)
	first := startServiceTask(t, service, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"})
	if err := service.Submit(first.NextTask.ID, "first", servicePayload(t, *first.NextTask.Contract)); err != nil {
		t.Fatal(err)
	}
	dependent := startServiceTask(t, service, Request{Goals: []string{"chapter-summary"}, ChapterID: "ch-0001"})
	if dependent.NextTask.Contract.Kind != "chapter-summary" {
		t.Fatal("fixture did not reuse fresh scene prerequisite")
	}
	alternative := startServiceTask(t, service, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001", Force: true})
	if err := service.Submit(alternative.NextTask.ID, "alternative", safetyResult(t, *alternative.NextTask.Contract, "Another scene interpretation")); err != nil {
		t.Fatal(err)
	}
	unrelated := startServiceTask(t, service, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0002"})
	chooseCandidate(t, p, candidateForTask(t, p, alternative.NextTask.ID))
	before := len(candidateRecords(t, p))
	if err := service.Submit(dependent.NextTask.ID, "stale-selection", servicePayload(t, *dependent.NextTask.Contract)); !errors.Is(err, ErrStaleInputs) {
		t.Fatalf("changed prerequisite accepted old dependent: %v", err)
	}
	if len(candidateRecords(t, p)) != before {
		t.Fatal("stale selected dependency published an artifact")
	}
	if err := service.Submit(unrelated.NextTask.ID, "unrelated", servicePayload(t, *unrelated.NextTask.Contract)); err != nil {
		t.Fatalf("selection invalidated unrelated leaf: %v", err)
	}
}

func TestCandidateStaleEffectiveProposalRequiresSelectingFreshAlternative(t *testing.T) {
	p, _ := inputProject(t)
	service := New(p)
	request := Request{Goals: []string{"chapter-summary"}, ChapterID: "ch-0001"}
	original := finishCandidateRun(t, service, startServiceTask(t, service, request))
	refreshRequest := request
	refreshRequest.Force = true
	refreshed := finishCandidateRun(t, service, startServiceTask(t, service, refreshRequest))
	if len(original) != 2 || len(refreshed) != 2 {
		t.Fatal("fixture requires complete original and alternative dependency chains")
	}
	chooseCandidate(t, p, refreshed[0])
	plan, err := service.Plan(request)
	if err != nil || len(plan.SelectionRequired) != 1 || plan.SelectionRequired[0].LogicalKey != "chapter-summary:ch-0001" {
		t.Fatalf("stale effective proposal silently chose an alternative: %+v %v", plan, err)
	}
	found := false
	for _, id := range plan.SelectionRequired[0].CandidateIDs {
		found = found || id == refreshed[1].ID
	}
	if !found {
		t.Fatal("selection inventory omitted valid fresh alternative")
	}
	if _, err := service.Start(request); !errors.Is(err, ErrSelectionRequired) {
		t.Fatalf("start ignored explicit selection requirement: %v", err)
	}
	chooseCandidate(t, p, refreshed[1])
	resolved, err := service.Plan(request)
	if err != nil || len(resolved.SelectionRequired) != 0 || len(resolved.Tasks) != 0 {
		t.Fatalf("explicit fresh selection did not restore reuse: %+v %v", resolved, err)
	}
}

func TestCandidateLegacyContractPlanKeepsHistoricalDependencyHashConvention(t *testing.T) {
	p, _ := inputProject(t)
	service := New(p)
	scene := startServiceTask(t, service, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"})
	if err := service.Submit(scene.NextTask.ID, "scene", servicePayload(t, *scene.NextTask.Contract)); err != nil {
		t.Fatal(err)
	}
	request := Request{Goals: []string{"chapter-summary"}, ChapterID: "ch-0001"}
	plan, err := service.Plan(request)
	if err != nil || len(plan.Tasks) != 1 {
		t.Fatalf("summary plan: %+v %v", plan, err)
	}
	contract := plan.Tasks[0].Contract
	for i := range contract.Dependencies {
		contract.Dependencies[i].CandidateID = ""
		contract.Dependencies[i].SelectionRevision = ""
		contract.Dependencies[i].PayloadHash = hashParts(string(contract.Dependencies[i].Payload))
	}
	contract.SelectionSignature = selectionSignature(contract.Dependencies)
	raw, err := json.Marshal(contract)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := json.Marshal(runScope{Request: request})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	run, _, err := repo.StartRun(manuscriptrepo.StartRunInput{RequestSignature: "legacy-contracted-summary", Goal: contract.Kind, ScopeJSON: string(scope), SourceSignature: plan.SourceSignature, PlanVersion: LegacyContractPlanVersion, Tasks: []manuscriptrepo.TaskDefinition{{Signature: hashParts(string(raw)), Instruction: Instruction(contract), ContractJSON: string(raw)}}})
	if err != nil {
		repo.Close()
		t.Fatal(err)
	}
	issued, err := repo.NextTask(run.ID)
	repo.Close()
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := New(p).Next(run.ID)
	if err != nil || resumed == nil || resumed.ID != issued.ID {
		t.Fatalf("legacy contract resume: %+v %v", resumed, err)
	}
	if err := New(p).Submit(issued.ID, "legacy-summary", servicePayload(t, *resumed.Contract)); err != nil {
		t.Fatalf("legacy dependency hash failed publication: %v", err)
	}
	record := candidateForTask(t, p, issued.ID)
	if record.ID == "" {
		t.Fatal("legacy accepted result was not published")
	}
	reused, err := service.Plan(request)
	if err != nil || len(reused.Tasks) != 0 {
		t.Fatalf("published legacy contract was not reusable: %+v %v", reused, err)
	}
	shown, err := service.ShowCandidate(record.ID, 0)
	if err != nil || shown.Freshness != "fresh" {
		t.Fatalf("catalog disagrees with reusable legacy contract freshness: %+v %v", shown, err)
	}
}

func TestCandidateCatalogIsBoundedPagedAndCompareMakesDeterministicDifferences(t *testing.T) {
	p, chapters := inputProject(t)
	service := New(p)
	request := Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0001"}
	a := finishCandidateRun(t, service, startServiceTask(t, service, request))[0]
	refresh := request
	refresh.Force = true
	started := startServiceTask(t, service, refresh)
	if err := service.Submit(started.NextTask.ID, "alternative", safetyResult(t, *started.NextTask.Contract, "Another scene")); err != nil {
		t.Fatal(err)
	}
	b := candidateForTask(t, p, started.NextTask.ID)
	finishCandidateRun(t, service, startServiceTask(t, service, Request{Goals: []string{"scene-analysis"}, ChapterID: "ch-0002"}))
	options := AnalysisListOptions{Kind: "scene-analysis", ChapterID: "ch-0001", MaxRecords: 1}
	first, err := service.ListCandidates(options)
	if err != nil || first.ReturnedRecords != 1 || len(first.Items) != 1 || first.Items[0].ID != a.ID || !first.Truncated || first.TruncationReason != "record_limit" || first.NextCursor == "" {
		t.Fatalf("bounded first page: %+v %v", first, err)
	}
	encoded, err := json.Marshal(first.Items[0])
	if err != nil {
		t.Fatal(err)
	}
	if first.ReturnedBytes != len(encoded) {
		t.Fatal("catalog byte accounting does not match returned summary JSON")
	}
	secondOptions := options
	secondOptions.Cursor = first.NextCursor
	second, err := service.ListCandidates(secondOptions)
	if err != nil || second.ReturnedRecords != 1 || second.Items[0].ID != b.ID || second.Truncated || second.NextCursor != "" {
		t.Fatalf("bounded final page: %+v %v", second, err)
	}
	wrong := secondOptions
	wrong.ChapterID = "ch-0002"
	if _, err := service.ListCandidates(wrong); !errors.Is(err, retrieval.ErrInvalidCursor) {
		t.Fatalf("cursor ignored different filter: %v", err)
	}
	smallOptions := options
	smallOptions.MaxBytes = 1
	small, err := service.ListCandidates(smallOptions)
	if err != nil || small.ReturnedRecords != 0 || !small.Truncated || small.TruncationReason != "oversized_record" || small.NextCursor == "" {
		t.Fatalf("oversized summary: %+v %v", small, err)
	}
	retryOptions := options
	retryOptions.MaxRecords = 20
	retryOptions.Cursor = small.NextCursor
	retried, err := service.ListCandidates(retryOptions)
	if err != nil || retried.ReturnedRecords != 2 || retried.Truncated {
		t.Fatalf("larger-budget retry skipped alternatives: %+v %v", retried, err)
	}
	if _, err := service.ShowCandidate(a.ID, 1); err == nil {
		t.Fatal("show ignored explicit byte cap")
	}
	shown, err := service.ShowCandidate(a.ID, 0)
	if err != nil || shown.Candidate.ID != a.ID || !shown.Effective || shown.Freshness != "fresh" || shown.Legacy {
		t.Fatalf("show: %+v %v", shown, err)
	}
	same, err := service.CompareCandidates(a.ID, a.ID)
	if err != nil || !same.Equal || len(same.Differences) != 0 {
		t.Fatalf("self comparison: %+v %v", same, err)
	}
	difference, err := service.CompareCandidates(a.ID, b.ID)
	if err != nil || difference.Equal {
		t.Fatalf("alternative comparison: %+v %v", difference, err)
	}
	fields := map[string]bool{}
	for _, item := range difference.Differences {
		fields[item.Field] = true
	}
	if !fields["payload"] || !fields["provenance"] || !fields["effective"] {
		t.Fatalf("comparison omitted factual differences: %+v", difference)
	}
	again, err := service.CompareCandidates(a.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(resultBytes(t, difference), resultBytes(t, again)) {
		t.Fatal("deterministic compare changed without state change")
	}
	assertStaleCursor := func(name string, mutate func()) {
		t.Helper()
		page, err := service.ListCandidates(options)
		if err != nil || page.NextCursor == "" {
			t.Fatalf("%s setup: %+v %v", name, page, err)
		}
		mutate()
		cursorOptions := options
		cursorOptions.Cursor = page.NextCursor
		if _, err := service.ListCandidates(cursorOptions); !errors.Is(err, retrieval.ErrStaleCursor) {
			t.Fatalf("%s change accepted old catalog cursor: %v", name, err)
		}
	}
	assertStaleCursor("selection", func() {
		selection, err := service.SelectCandidate(b.ID, a.ID, "", b.PayloadHash, "explicit alternative choice")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.SelectCandidate(a.ID, a.ID, "", a.PayloadHash, "stale selection observation"); !errors.Is(err, candidate.ErrConflict) {
			t.Fatalf("selection ignored stale expectation: %v", err)
		}
		if _, err := service.SelectCandidate(a.ID, b.ID, selection.ID, "wrong-base-hash", ""); !errors.Is(err, candidate.ErrConflict) {
			t.Fatalf("selection ignored payload hash: %v", err)
		}
		events, err := candidate.LoadSelections(p.Dir)
		if err != nil || len(events) != 1 {
			t.Fatalf("rejected selection appended event: %d %v", len(events), err)
		}
	})
	assertStaleCursor("review", func() {
		item, err := review.Open(p).Show("candidate:" + a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := review.Open(p).Decide(item.Target, "accept", item.BaseHash, item.Revision, ""); err != nil {
			t.Fatal(err)
		}
	})
	assertStaleCursor("author context", func() {
		if _, err := authorcontext.Apply(p.Dir, authorcontext.Proposal{Action: "create", Kind: "intent", Text: "Mara remains uncertain."}, authorcontext.Authorization{Actor: "author", Source: "explicit catalog test instruction"}); err != nil {
			t.Fatal(err)
		}
	})
	assertStaleCursor("source", func() {
		chapters[1].Blocks[0].Text = "Elias leaves."
		if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapters[1]); err != nil {
			t.Fatal(err)
		}
	})
	assertStaleCursor("publication", func() { finishCandidateRun(t, service, startServiceTask(t, service, refresh)) })
}
