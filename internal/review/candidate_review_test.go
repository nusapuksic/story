package review

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
	"github.com/nusapuksic/story/internal/store"
)

func publishReviewCandidate(t *testing.T, p *project.Project, key, summary string) candidate.Record {
	t.Helper()
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	_, refs, err := repo.EvidenceSnapshot()
	repo.Close()
	if err != nil {
		t.Fatal(err)
	}
	ref := refs[0]
	citations := []candidate.Citation{{ParagraphID: ref.ParagraphID, ParagraphRevisionID: ref.ParagraphRevisionID, SourceRevisionID: ref.SourceRevisionID}}
	payload, err := json.Marshal(map[string]any{"version": "story-task-result-v1", "kind": "chapter-summary", "outcome": "supported", "citations": citations, "payload": map[string]any{"summary": summary, "claims": []any{map[string]any{"statement": summary, "evidence": citations}}}})
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := reviewlog.LockProject(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	record, created, err := candidate.PublishLocked(p.Dir, candidate.Input{LogicalKey: "chapter-summary:ch-0001", Kind: "chapter-summary", ChapterID: "ch-0001", RunID: ids.NewCompileRunID(), TaskID: ids.NewTaskID(), TaskSignature: "review-fixture-task:" + key, SourceSignature: "review-fixture-source", SelectionSignature: "review-fixture-selection", ContractVersion: "story-task-v1", InstructionVersion: "story-analysis-v1", SubmissionKey: key, Submission: string(payload), Contract: json.RawMessage(`{}`), Payload: payload, Provenance: json.RawMessage(`{"host":"review-test"}`), Citations: citations})
	if err != nil || !created {
		t.Fatalf("publish fixture: %+v created=%v err=%v", record, created, err)
	}
	return record
}

func selectReviewCandidate(t *testing.T, p *project.Project, record candidate.Record) {
	t.Helper()
	unlock, err := reviewlog.LockProject(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	records, err := candidate.Load(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	selections, err := candidate.LoadSelections(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	effective, revision, ok, err := candidate.EffectiveState(records, selections, record.LogicalKey)
	if err != nil || !ok {
		t.Fatalf("effective=%+v ok=%v err=%v", effective, ok, err)
	}
	if _, err := candidate.SelectLocked(p.Dir, record.ID, effective.ID, revision, record.PayloadHash, "explicit author selection in review test"); err != nil {
		t.Fatal(err)
	}
}

func TestCandidateAcceptanceStaysBoundAcrossAlternativeSelection(t *testing.T) {
	p := reviewFixture(t)
	first := publishReviewCandidate(t, p, "first", "Mara receives the letter.")
	second := publishReviewCandidate(t, p, "second", "Mara guards the letter.")
	service := Open(p)
	a, err := service.Show("candidate:" + first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if a.Type != "analysis_candidate" || a.ChapterID != "ch-0001" || a.Inactive || "sha256:"+a.BaseHash != first.PayloadHash {
		t.Fatalf("candidate review envelope: %+v", a)
	}
	accepted, err := service.Decide(a.Target, "accept", a.BaseHash, a.Revision, "accept exact candidate")
	if err != nil || accepted.Status != "accepted" {
		t.Fatalf("accept=%+v err=%v", accepted, err)
	}
	selectReviewCandidate(t, p, second)
	unchanged, err := service.Show(a.Target)
	if err != nil || unchanged.Status != "accepted" || unchanged.Revision != accepted.Revision || unchanged.BaseHash != accepted.BaseHash {
		t.Fatalf("selection changed old acceptance: %+v %v", unchanged, err)
	}
	b, err := service.Show("candidate:" + second.ID)
	if err != nil || b.Status != "unreviewed" || b.Revision != "" || b.Inactive {
		t.Fatalf("acceptance transferred to selected alternative: %+v %v", b, err)
	}
	listed, err := service.List()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, item := range listed {
		if item.Type == "analysis_candidate" {
			count++
			if item.Inactive {
				t.Fatal("alternative became unreviewable")
			}
		}
	}
	if count != 2 {
		t.Fatalf("review list has %d candidate alternatives", count)
	}
	if err := store.Rebuild(p); err != nil {
		t.Fatalf("candidate review poisoned legacy projection rebuild: %v", err)
	}
	st, err := store.Open(p.Path(project.IndexPath))
	if err != nil {
		t.Fatal(err)
	}
	card, err := st.InspectSceneCard("sc-1")
	st.Close()
	if err != nil || card.Status == "accepted" {
		t.Fatalf("candidate acceptance transferred to legacy projection: %+v %v", card, err)
	}
}

func TestCandidateReviewRejectsStaleExpectationsAndImmutableDraftsWithoutAppend(t *testing.T) {
	p := reviewFixture(t)
	record := publishReviewCandidate(t, p, "candidate", "Mara receives the letter.")
	service := Open(p)
	item, err := service.Show("candidate:" + record.ID)
	if err != nil {
		t.Fatal(err)
	}
	noted, err := service.Decide(item.Target, "note", item.BaseHash, item.Revision, "author note")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(service.journalPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Decide(item.Target, "accept", item.BaseHash, item.Revision, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	if _, err := service.Decide(item.Target, "accept", strings.Repeat("0", 64), noted.Revision, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale base: %v", err)
	}
	if _, err := service.Save(item.Target, json.RawMessage(`{"summary":"replacement"}`), noted.BaseHash, noted.Revision, ""); !errors.Is(err, ErrImmutableCandidate) {
		t.Fatalf("mutable candidate draft: %v", err)
	}
	if _, err := service.Supersede(item.Target, "candidate:another", noted.BaseHash, noted.Revision, ""); !errors.Is(err, ErrImmutableCandidate) {
		t.Fatalf("candidate supersede bypassed selection: %v", err)
	}
	after, err := os.ReadFile(service.journalPath())
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("rejected review appended journal bytes: %v", err)
	}
	current := noted
	for _, step := range []struct{ action, status string }{{"accept", "accepted"}, {"reject", "rejected"}, {"undo", "unreviewed"}} {
		current, err = service.Decide(current.Target, step.action, current.BaseHash, current.Revision, "")
		if err != nil || current.Status != step.status {
			t.Fatalf("%s: %+v %v", step.action, current, err)
		}
	}
	events, err := reviewlog.Load(service.journalPath())
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 4 {
		t.Fatalf("events=%d", len(events))
	}
	for _, event := range events {
		if event.CandidateID != record.ID || event.Target != "candidate:"+record.ID || event.BaseHash != item.BaseHash {
			t.Fatalf("review lost exact candidate/base binding: %+v", event)
		}
	}
}

func TestCandidateReviewUsesHistoricalParagraphWithoutDisposableIndex(t *testing.T) {
	p := reviewFixture(t)
	record := publishReviewCandidate(t, p, "historical", "Mara receives the letter.")
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	chapters, err := repo.CurrentChapters()
	if err != nil {
		repo.Close()
		t.Fatal(err)
	}
	chapters[0].Blocks[0].Text = "Mara burns the letter."
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapters[0]); err != nil {
		repo.Close()
		t.Fatal(err)
	}
	if _, err := repo.CommitSync(manuscriptrepo.SyncInput{Signature: "review-historical-sync", MatchingPolicyVersion: "test", Chapters: chapters}); err != nil {
		repo.Close()
		t.Fatal(err)
	}
	repo.Close()
	if err := os.Remove(p.Path(project.IndexPath)); err != nil {
		t.Fatal(err)
	}
	service := Open(p)
	item, err := service.Show("candidate:" + record.ID)
	if err != nil || len(item.Paragraphs) != 1 {
		t.Fatalf("historical show: %+v %v", item, err)
	}
	paragraph := item.Paragraphs[0]
	if paragraph.Text != "Mara receives the letter." || paragraph.ParagraphRevisionID != record.Citations[0].ParagraphRevisionID || paragraph.SourceRevisionID != record.Citations[0].SourceRevisionID {
		t.Fatalf("historical citation substituted current source: %+v", paragraph)
	}
	accepted, err := service.Decide(item.Target, "accept", item.BaseHash, item.Revision, "accept the historical candidate")
	if err != nil || accepted.Status != "accepted" {
		t.Fatalf("index-free candidate decision: %+v %v", accepted, err)
	}
	if _, err := os.Stat(p.Path(project.IndexPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("candidate review recreated disposable index: %v", err)
	}
}
