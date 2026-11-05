package candidate_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/reviewlog"
)

func catalogPublish(t *testing.T, dir, task, summary string) candidate.Record {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"summary": summary, "citations": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := reviewlog.LockProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	record, created, err := candidate.PublishLocked(dir, candidate.Input{LogicalKey: "scene-analysis:ch-0001", Kind: "scene-analysis", ChapterID: "ch-0001", RunID: "run-" + task, TaskID: task, TaskSignature: "signature-" + task, SourceSignature: "source", ContextSignature: "context", SelectionSignature: "selection", ContractVersion: "contract-v1", InstructionVersion: "instruction-v1", SubmissionKey: "submission-" + task, Submission: string(payload), Contract: json.RawMessage(`{"version":"contract-v1"}`), Payload: payload, Citations: []candidate.Citation{}, Provenance: json.RawMessage(`{"host":"test-host"}`)})
	if err != nil || !created {
		t.Fatalf("publish: %+v %v %v", record, created, err)
	}
	return record
}

func catalogReviewEvent(t *testing.T, dir, target string, payload json.RawMessage) {
	t.Helper()
	path := filepath.Join(dir, "reviews", "decisions.jsonl")
	events, err := reviewlog.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	base, err := reviewlog.Hash(payload)
	if err != nil {
		t.Fatal(err)
	}
	parent := ""
	for _, event := range events {
		if event.Target == target {
			parent = event.EventID
		}
	}
	event := reviewlog.Event{Version: reviewlog.Version, EventID: "review-" + target, Target: target, BaseHash: base, ParentRevision: parent, Action: "accept", Timestamp: "2026-11-05T00:00:00Z"}
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogKeepsCandidateReviewAndSelectionIndependent(t *testing.T) {
	dir := t.TempDir()
	first := catalogPublish(t, dir, "task-one", "First proposal.")
	second := catalogPublish(t, dir, "task-two", "Alternative proposal.")
	catalogReviewEvent(t, dir, "candidate:"+first.ID, first.Payload)
	views, err := candidate.Catalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 {
		t.Fatalf("candidate journal was wrapped again as legacy: %+v", views)
	}
	byID := map[string]candidate.View{}
	for _, view := range views {
		byID[view.Candidate.ID] = view
	}
	if byID[first.ID].ReviewStatus != "accepted" || !byID[first.ID].Effective || byID[second.ID].ReviewStatus != "unreviewed" || byID[second.ID].Effective {
		t.Fatalf("review or selection transferred: %+v", views)
	}
	unlock, err := reviewlog.LockProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := candidate.SelectLocked(dir, second.ID, first.ID, "", second.PayloadHash, "Choose the alternative.")
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	views, err = candidate.Catalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, view := range views {
		byID[view.Candidate.ID] = view
	}
	if byID[first.ID].ReviewStatus != "accepted" || byID[first.ID].Effective || byID[second.ID].ReviewStatus != "unreviewed" || !byID[second.ID].Effective || byID[second.ID].SelectionRevision != selection.ID {
		t.Fatalf("selection changed candidate acceptance: %+v", views)
	}
	for _, view := range views {
		if view.Legacy || view.Freshness != "not_evaluated" || view.Origin != candidate.Path {
			t.Fatalf("unsupported freshness or origin: %+v", view)
		}
	}
}

func TestLegacyWrapperIDsIgnoreLinePositionFormattingAndDuplicateRows(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "model"), 0700); err != nil {
		t.Fatal(err)
	}
	first := `{"record_type":"chapter_summary","chapter_id":"ch-0001","summary":"One","evidence":["p-1"]}`
	reformatted := `{ "summary": "One", "evidence": ["p-1"], "chapter_id": "ch-0001", "record_type": "chapter_summary" }`
	second := `{"record_type":"chapter_summary","chapter_id":"ch-0002","summary":"Two","evidence":["p-2"]}`
	path := filepath.Join(dir, "model", "summaries.jsonl")
	original := []byte(first + "\n" + reformatted + "\n" + second + "\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	catalogReviewEvent(t, dir, "chapter_summary:ch-0001", json.RawMessage(first))
	before, err := candidate.Catalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 2 {
		t.Fatalf("duplicate legacy record not collapsed: %+v", before)
	}
	ids := map[string]string{}
	for _, view := range before {
		ids[view.Candidate.LogicalKey] = view.Candidate.ID
		if !view.Legacy || view.Effective || view.Freshness != "unknown_revision_binding" || len(view.Candidate.Citations) != 0 {
			t.Fatalf("legacy wrapper implied revision truth: %+v", view)
		}
		if view.Candidate.ChapterID == "ch-0001" && (view.ReviewStatus != "accepted" || !reflect.DeepEqual(view.LegacyEvidence, []string{"p-1"})) {
			t.Fatalf("legacy review/evidence not preserved: %+v", view)
		}
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, original) {
		t.Fatal("catalog changed legacy source")
	}
	unknown := `{"new_field":"Unrelated row without an operational ID."}`
	if err := os.WriteFile(path, []byte(unknown+"\n\n"+second+"\n"+reformatted+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	after, err := candidate.Catalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, view := range after {
		if previous, known := ids[view.Candidate.LogicalKey]; known && view.Candidate.ID != previous {
			t.Fatalf("line insertion/reorder changed wrapper ID: %+v", view)
		}
	}
}

func TestLegacyWrappersKeepChangedPayloadAlternativesAndOriginalReviewTargets(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "model"), 0700); err != nil {
		t.Fatal(err)
	}
	card := `{"record_type":"scene_card","scene_id":"sc-1","summary":"Original","claims":[{"statement":"Mara left.","evidence":["p-1"]}]}`
	changed := strings.Replace(card, "Original", "Alternative", 1)
	book := `{"record_type":"book_summary","summary":"A book.","evidence":["chapter_summary:ch-0001"]}`
	if err := os.WriteFile(filepath.Join(dir, "model", "scenes.jsonl"), []byte(card+"\n"+changed+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "model", "summaries.jsonl"), []byte(book+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	catalogReviewEvent(t, dir, "scene_card:sc-1", json.RawMessage(card))
	catalogReviewEvent(t, dir, "book_summary", json.RawMessage(book))
	views, err := candidate.Catalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 3 {
		t.Fatalf("legacy alternatives collapsed: %+v", views)
	}
	accepted, stale := 0, 0
	for _, view := range views {
		switch view.ReviewStatus {
		case "accepted":
			accepted++
		case "stale":
			stale++
		}
		if view.Candidate.Kind == "scene_card" && view.ReviewTarget != "scene_card:sc-1" {
			t.Fatalf("wrong legacy scene review target: %+v", view)
		}
	}
	if accepted != 2 || stale != 1 {
		t.Fatalf("legacy review base hashes not respected: %+v", views)
	}
}

func TestLegacyCharacterIdentitySnapshotHasStableAggregateReviewWrapper(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "model"), 0700); err != nil {
		t.Fatal(err)
	}
	identity := `{"record_type":"character_identity","character_id":"character-1","source_entity_ids":["entity-1"],"canonical_name":"Mara","generation":{"run_id":"old-run","model":"old-model","prompt_version":"old-prompt","generated_at":"old-time"},"status":"generated"}`
	snapshot := `{"record_type":"character_identities_snapshot","identity_count":1,"run_id":"old-run"}`
	if err := os.WriteFile(filepath.Join(dir, "model", "character_identities.jsonl"), []byte(identity+"\n"+snapshot+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	catalogReviewEvent(t, dir, "character_identities", json.RawMessage("["+identity+"]"))
	views, err := candidate.Catalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, view := range views {
		if view.Candidate.Kind == "character_identities" {
			found = true
			if view.ReviewTarget != "character_identities" || view.ReviewStatus != "accepted" {
				t.Fatalf("aggregate review binding lost: %+v", view)
			}
		}
	}
	if !found {
		t.Fatal("missing historical identity review wrapper")
	}
}

func TestLegacyIdentityAggregateMatchesHistoricalMissingFieldDefaults(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "model"), 0700); err != nil {
		t.Fatal(err)
	}
	identity := `{"record_type":"character_identity","character_id":"character-1","canonical_name":"Mara"}`
	if err := os.WriteFile(filepath.Join(dir, "model", "character_identities.jsonl"), []byte(identity+"\n"+`{"record_type":"character_identities_snapshot","identity_count":1}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	base := json.RawMessage(`[{"record_type":"character_identity","character_id":"character-1","source_entity_ids":null,"canonical_name":"Mara","generation":{"run_id":"","model":"","prompt_version":"","generated_at":""},"status":""}]`)
	catalogReviewEvent(t, dir, "character_identities", base)
	views, err := candidate.Catalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, view := range views {
		if view.Candidate.Kind == "character_identities" {
			if view.ReviewStatus != "accepted" {
				t.Fatalf("historical schema defaults changed review hash: %+v", view)
			}
			return
		}
	}
	t.Fatal("aggregate wrapper missing")
}

func TestLegacyAcceptedDraftRemainsVisibleWithoutReplacingImmutableBase(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "model"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "reviews"), 0700); err != nil {
		t.Fatal(err)
	}
	base := json.RawMessage(`{"record_type":"chapter_summary","chapter_id":"ch-0001","summary":"Generated"}`)
	replacement := json.RawMessage(`{"record_type":"chapter_summary","chapter_id":"ch-0001","summary":"Author correction"}`)
	if err := os.WriteFile(filepath.Join(dir, "model", "summaries.jsonl"), append(append([]byte{}, base...), '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := reviewlog.Hash(base)
	if err != nil {
		t.Fatal(err)
	}
	events := []reviewlog.Event{
		{Version: 1, EventID: "draft-review", Target: "chapter_summary:ch-0001", BaseHash: hash, Action: "draft", Replacement: replacement, Timestamp: "2026-11-05T00:00:00Z"},
		{Version: 1, EventID: "accept-review", ParentRevision: "draft-review", Target: "chapter_summary:ch-0001", BaseHash: hash, Action: "accept", Timestamp: "2026-11-05T00:01:00Z"},
	}
	var journal []byte
	for _, event := range events {
		raw, _ := json.Marshal(event)
		journal = append(journal, raw...)
		journal = append(journal, '\n')
	}
	if err := os.WriteFile(filepath.Join(dir, "reviews", "decisions.jsonl"), journal, 0600); err != nil {
		t.Fatal(err)
	}
	views, err := candidate.Catalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 {
		t.Fatal("unexpected wrappers")
	}
	view := views[0]
	var actual map[string]any
	if err := json.Unmarshal(view.ReviewReplacement, &actual); err != nil {
		t.Fatal(err)
	}
	if view.ReviewStatus != "accepted" || actual["summary"] != "Author correction" || bytes.Contains(view.Candidate.Payload, []byte("Author correction")) {
		t.Fatalf("legacy correction hidden or base replaced: %+v", view)
	}
}

func TestCompareIsDeterministicAndIncludesEvidenceProvenanceReviewAndFreshness(t *testing.T) {
	dir := t.TempDir()
	first := catalogPublish(t, dir, "task-one", "One")
	second := catalogPublish(t, dir, "task-two", "Two")
	left := candidate.View{Candidate: first, Freshness: "fresh", ReviewStatus: "accepted"}
	right := candidate.View{Candidate: second, Freshness: "stale", ReviewStatus: "unreviewed"}
	right.Candidate.Citations = []candidate.Citation{{ParagraphID: "p-2", ParagraphRevisionID: "rev-2", SourceRevisionID: "src-2"}}
	right.Candidate.SourceSignature = "different-source"
	right.Candidate.ContextSignature = "different-context"
	right.Candidate.SelectionSignature = "different-selection"
	right.Candidate.InstructionVersion = "instruction-v2"
	right.Candidate.Provenance = json.RawMessage(`{"host":"another-host"}`)
	firstCompare, err := candidate.CompareViews(left, right)
	if err != nil {
		t.Fatal(err)
	}
	again, err := candidate.CompareViews(left, right)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(firstCompare)
	b, _ := json.Marshal(again)
	if firstCompare.Equal || !bytes.Equal(a, b) {
		t.Fatal("comparison is not deterministic")
	}
	fields := map[string]bool{}
	for _, difference := range firstCompare.Differences {
		fields[difference.Field] = true
	}
	for _, field := range []string{"payload", "citations", "source_signature", "context_signature", "selection_signature", "instruction_version", "provenance", "review_status", "freshness"} {
		if !fields[field] {
			t.Errorf("missing comparison field %s", field)
		}
	}
	same, err := candidate.Compare(dir, first.ID, first.ID)
	if err != nil || !same.Equal || len(same.Differences) != 0 {
		t.Fatalf("self comparison: %+v %v", same, err)
	}
	if _, err := candidate.Compare(dir, "missing", first.ID); !errors.Is(err, candidate.ErrNotFound) {
		t.Fatalf("unknown candidate: %v", err)
	}
}

func TestCompareCanonicalJSONAndResponseBudget(t *testing.T) {
	left := candidate.View{Candidate: candidate.Record{ID: "left", Payload: json.RawMessage(`{"a":1,"b":2}`), Contract: json.RawMessage(`{"a":1,"b":2}`)}}
	right := left
	right.Candidate.ID = "right"
	right.Candidate.Payload = json.RawMessage(`{ "b": 2, "a": 1 }`)
	right.Candidate.Contract = json.RawMessage(`{"b":2,"a":1}`)
	comparison, err := candidate.CompareViews(left, right)
	if err != nil || !comparison.Equal {
		t.Fatalf("JSON formatting created differences: %+v %v", comparison, err)
	}
	padding := strings.Repeat("a", candidate.MaxCompareBytes)
	left.Candidate.Contract, _ = json.Marshal(map[string]string{"padding": padding})
	right.Candidate.Contract, _ = json.Marshal(map[string]string{"padding": padding + "b"})
	if _, err := candidate.CompareViews(left, right); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("unbounded comparison response: %v", err)
	}
}

func TestCatalogEmptyAndMalformedLegacyAreReadOnly(t *testing.T) {
	dir := t.TempDir()
	views, err := candidate.Catalog(dir)
	if err != nil || len(views) != 0 {
		t.Fatalf("empty catalog: %+v %v", views, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("catalog created files in an empty directory")
	}
	if err := os.MkdirAll(filepath.Join(dir, "model"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "model", "unknown.jsonl")
	raw := []byte("{broken}\n")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := candidate.Catalog(dir); err == nil {
		t.Fatal("malformed legacy JSON silently skipped")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, raw) {
		t.Fatal("catalog changed malformed artifact")
	}
}
