package store_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
	"github.com/nusapuksic/story/internal/store"
)

func TestRebuildReplaysReviewedCardAndSummary(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	baseCard := map[string]any{
		"record_type": "scene_card", "scene_id": "sc-01", "title": "Old title", "summary": "Old card text",
		"status": "generated", "themes": []string{"oldtheme"},
		"claims": []any{map[string]any{"statement": "Old claim", "evidence": []string{p1}}},
	}
	cardEdit := map[string]any{
		"record_type": "scene_card", "scene_id": "sc-01", "title": "Revised title", "summary": "Revised card text",
		"status": "generated", "themes": []string{"newtheme"},
		"claims": []any{map[string]any{"statement": "Revised claim", "evidence": []string{p3}}},
	}
	writeScenesJSONL(t, p, []any{
		map[string]any{"record_type": "scene", "id": "sc-01", "chapter_id": "ch-0001", "paragraph_start": p1, "paragraph_end": p3, "ordinal": 1, "boundary_source": "chapter_end", "status": "generated"},
		map[string]any{"record_type": "chapter_snapshot", "chapter_id": "ch-0001", "scene_count": 1, "committed_at": "2026-01-01T00:00:00Z"},
		baseCard,
	})
	baseSummary := map[string]any{"record_type": "chapter_summary", "chapter_id": "ch-0001", "summary": "Old summary text", "evidence": []string{p1}, "status": "generated"}
	summaryEdit := map[string]any{"record_type": "chapter_summary", "chapter_id": "ch-0001", "summary": "Revised summary text", "evidence": []string{p3}, "status": "generated"}
	writeSummariesJSONL(t, p, []any{baseSummary})

	cardHash, _ := reviewlog.Hash(mustJSON(t, baseCard))
	summaryHash, _ := reviewlog.Hash(mustJSON(t, baseSummary))
	writeReviews(t, p, []reviewlog.Event{
		{Version: 1, EventID: "r-1", Target: "scene_card:sc-01", BaseHash: cardHash, Action: "draft", Replacement: mustJSON(t, cardEdit), Timestamp: "2026-01-02T00:00:00Z"},
		{Version: 1, EventID: "r-2", Target: "scene_card:sc-01", BaseHash: cardHash, ParentRevision: "r-1", Action: "accept", Timestamp: "2026-01-02T00:01:00Z"},
		{Version: 1, EventID: "r-3", Target: "chapter_summary:ch-0001", BaseHash: summaryHash, Action: "draft", Replacement: mustJSON(t, summaryEdit), Timestamp: "2026-01-02T00:02:00Z"},
		{Version: 1, EventID: "r-4", Target: "chapter_summary:ch-0001", BaseHash: summaryHash, ParentRevision: "r-3", Action: "accept", Timestamp: "2026-01-02T00:03:00Z"},
	})
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	st := openProjectStore(t, p)
	card, err := st.InspectSceneCard("sc-01")
	if err != nil || card.Title != "Revised title" || card.Status != "accepted" || len(card.Evidence) != 1 || card.Evidence[0] != p3 {
		t.Fatalf("reviewed card = %#v, %v", card, err)
	}
	if found, err := st.SearchSceneCards("Revised", 10); err != nil || len(found) != 1 {
		t.Fatalf("reviewed card FTS = %#v, %v", found, err)
	}
	if found, err := st.SearchSceneCards("Old", 10); err != nil || len(found) != 0 {
		t.Fatalf("old card remains in FTS = %#v, %v", found, err)
	}
	refs, err := st.ReverseIndexRefs("theme", "newtheme")
	if err != nil || len(refs) != 1 {
		t.Fatalf("reviewed reverse refs = %#v, %v", refs, err)
	}
	summary, err := st.InspectSummary("ch-0001")
	if err != nil || summary.Summary != "Revised summary text" || summary.Status != "accepted" {
		t.Fatalf("reviewed summary = %#v, %v", summary, err)
	}
	if found, err := st.SearchSummaries("Revised", "", 10); err != nil || len(found) != 1 {
		t.Fatalf("reviewed summary FTS = %#v, %v", found, err)
	}
	if err := st.ApplyReviews(p); err != nil {
		t.Fatalf("idempotent review replay: %v", err)
	}
	card, err = st.InspectSceneCard("sc-01")
	if err != nil || card.Status != "accepted" || card.Title != "Revised title" {
		t.Fatalf("review after second replay = %#v, %v", card, err)
	}
}

func TestRebuildMakesReviewStaleAfterGeneratedRecordChanges(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	base := map[string]any{"record_type": "scene_card", "scene_id": "sc-01", "title": "Original", "summary": "Original text", "evidence": []string{p1}, "status": "verified"}
	writeScenesJSONL(t, p, []any{
		map[string]any{"record_type": "scene", "id": "sc-01", "chapter_id": "ch-0001", "paragraph_start": p1, "paragraph_end": p3, "ordinal": 1, "boundary_source": "chapter_end", "status": "generated"},
		map[string]any{"record_type": "chapter_snapshot", "chapter_id": "ch-0001", "scene_count": 1, "committed_at": "2026-01-01T00:00:00Z"},
		base,
	})
	hash, _ := reviewlog.Hash(mustJSON(t, base))
	writeReviews(t, p, []reviewlog.Event{{Version: 1, EventID: "r-1", Target: "scene_card:sc-01", BaseHash: hash, Action: "accept", Timestamp: "2026-01-02T00:00:00Z"}})
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	// A compile may rewrite the same generated base into the live index.
	// Journal replay must restore the acceptance before dependent layers run.
	stBefore := openProjectStore(t, p)
	regenerated, err := stBefore.InspectSceneCard("sc-01")
	if err != nil {
		t.Fatal(err)
	}
	regenerated.Status = "verified"
	if err := stBefore.InsertSceneCard(regenerated); err != nil {
		t.Fatal(err)
	}
	if err := stBefore.ApplyReviews(p); err != nil {
		t.Fatal(err)
	}
	regenerated, err = stBefore.InspectSceneCard("sc-01")
	if err != nil || regenerated.Status != "accepted" {
		t.Fatalf("replayed after incremental compile = %#v, %v", regenerated, err)
	}
	if err := stBefore.Close(); err != nil {
		t.Fatal(err)
	}
	changed := map[string]any{"record_type": "scene_card", "scene_id": "sc-01", "title": "New model result", "summary": "New text", "evidence": []string{p1}, "status": "verified"}
	writeScenesJSONL(t, p, []any{
		map[string]any{"record_type": "scene", "id": "sc-01", "chapter_id": "ch-0001", "paragraph_start": p1, "paragraph_end": p3, "ordinal": 1, "boundary_source": "chapter_end", "status": "generated"},
		map[string]any{"record_type": "chapter_snapshot", "chapter_id": "ch-0001", "scene_count": 1, "committed_at": "2026-01-01T00:00:00Z"},
		changed,
	})
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	st := openProjectStore(t, p)
	card, err := st.InspectSceneCard("sc-01")
	if err != nil || card.Title != "New model result" || card.Status != "stale" {
		t.Fatalf("new generated card = %#v, %v", card, err)
	}
	if found, err := st.SearchSceneCardsByStatusPolicy("New", store.SceneCardStatusIncludeGenerated, 10); err != nil || len(found) != 0 {
		t.Fatalf("stale card search = %#v, %v", found, err)
	}
}

func TestRebuildRejectsInvalidReviewedEvidenceWithoutReplacingIndex(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	base := map[string]any{"record_type": "scene_card", "scene_id": "sc-01", "title": "Original", "summary": "Original text", "evidence": []string{p1}, "status": "generated"}
	writeScenesJSONL(t, p, []any{
		map[string]any{"record_type": "scene", "id": "sc-01", "chapter_id": "ch-0001", "paragraph_start": p1, "paragraph_end": p3, "ordinal": 1, "boundary_source": "chapter_end", "status": "generated"},
		map[string]any{"record_type": "chapter_snapshot", "chapter_id": "ch-0001", "scene_count": 1, "committed_at": "2026-01-01T00:00:00Z"},
		base,
	})
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	hash, _ := reviewlog.Hash(mustJSON(t, base))
	bad := map[string]any{"record_type": "scene_card", "scene_id": "sc-01", "title": "Bad", "summary": "Bad evidence", "claims": []any{map[string]any{"evidence": []string{"p-missing"}}}}
	writeReviews(t, p, []reviewlog.Event{{Version: 1, EventID: "r-1", Target: "scene_card:sc-01", BaseHash: hash, Action: "draft", Replacement: mustJSON(t, bad), Timestamp: "2026-01-02T00:00:00Z"}})
	if err := store.Rebuild(p); err == nil || !strings.Contains(err.Error(), "unknown evidence paragraph") {
		t.Fatalf("Rebuild error = %v", err)
	}
	card, err := openProjectStore(t, p).InspectSceneCard("sc-01")
	if err != nil || card.Title != "Original" {
		t.Fatalf("old index lost after failure = %#v, %v", card, err)
	}
}

func TestReviewedCardMakesOlderSummariesStale(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	baseCard := map[string]any{"record_type": "scene_card", "scene_id": "sc-01", "title": "Old", "summary": "Old text", "evidence": []string{p1}, "status": "generated"}
	cardEdit := map[string]any{"record_type": "scene_card", "scene_id": "sc-01", "title": "Corrected", "summary": "Corrected text", "evidence": []string{p1}, "status": "generated"}
	writeScenesJSONL(t, p, []any{
		map[string]any{"record_type": "scene", "id": "sc-01", "chapter_id": "ch-0001", "paragraph_start": p1, "paragraph_end": p3, "ordinal": 1, "boundary_source": "chapter_end", "status": "generated"},
		map[string]any{"record_type": "chapter_snapshot", "chapter_id": "ch-0001", "scene_count": 1, "committed_at": "2026-01-01T00:00:00Z"},
		baseCard,
	})
	writeSummariesJSONL(t, p, []any{
		map[string]any{"record_type": "chapter_summary", "chapter_id": "ch-0001", "summary": "Old chapter", "evidence": []string{p1}, "generation": map[string]any{"generated_at": "2026-01-01T00:00:00Z"}, "status": "generated"},
		map[string]any{"record_type": "book_summary", "summary": "Old book", "evidence": []string{"ch-0001"}, "generation": map[string]any{"generated_at": "2026-01-01T00:01:00Z"}, "status": "generated"},
	})
	hash, _ := reviewlog.Hash(mustJSON(t, baseCard))
	writeReviews(t, p, []reviewlog.Event{{Version: 1, EventID: "r-1", Target: "scene_card:sc-01", BaseHash: hash, Action: "draft", Replacement: mustJSON(t, cardEdit), Timestamp: "2026-01-02T00:00:00Z"}})
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	st := openProjectStore(t, p)
	for _, target := range []string{"ch-0001", "book"} {
		summary, err := st.InspectSummary(target)
		if err != nil || summary.Status != "stale" {
			t.Fatalf("%s = %#v, %v; want stale", target, summary, err)
		}
	}
	if found, err := st.SearchSummaries("Old", "", 10); err != nil || len(found) != 0 {
		t.Fatalf("stale summaries found by search: %#v, %v", found, err)
	}
	if rows, err := st.SummaryRowsForChapter(""); err != nil || len(rows) != 0 {
		t.Fatalf("stale summaries used for query: %#v, %v", rows, err)
	}
}

func TestReviewedIdentityMakesOlderBookSummaryStale(t *testing.T) {
	p, p1, _, _ := newProjectWithChapter(t)
	writeSummariesJSONL(t, p, []any{
		map[string]any{"record_type": "chapter_summary", "chapter_id": "ch-0001", "summary": "Chapter text", "evidence": []string{p1}, "status": "generated"},
		map[string]any{"record_type": "book_summary", "summary": "Book text", "evidence": []string{"ch-0001"}, "generation": map[string]any{"generated_at": "2026-01-01T00:00:00Z"}, "status": "generated"},
	})
	base := map[string]any{"record_type": "character_identity", "character_id": "char-1", "source_entity_ids": []string{"e-1"}, "canonical_name": "Mara", "status": "generated"}
	var identityLines []byte
	for _, value := range []any{base, map[string]any{"record_type": "character_identities_snapshot", "identity_count": 1}} {
		identityLines = append(identityLines, mustJSON(t, value)...)
		identityLines = append(identityLines, '\n')
	}
	if err := os.WriteFile(p.Path(filepath.Join(project.ModelDir, "character_identities.jsonl")), identityLines, 0o644); err != nil {
		t.Fatal(err)
	}
	hash, _ := reviewlog.Hash(mustJSON(t, []any{base}))
	edit := map[string]any{"record_type": "character_identity", "character_id": "char-1", "source_entity_ids": []string{"e-1"}, "canonical_name": "Maria", "status": "generated"}
	writeReviews(t, p, []reviewlog.Event{{Version: 1, EventID: "r-1", Target: "character_identities", BaseHash: hash, Action: "draft", Replacement: mustJSON(t, []any{edit}), Timestamp: "2026-01-02T00:00:00Z"}})
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	book, err := openProjectStore(t, p).InspectSummary("book")
	if err != nil || book.Status != "stale" {
		t.Fatalf("book summary = %#v, %v; want stale", book, err)
	}
}

func mustJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeReviews(t *testing.T, p *project.Project, events []reviewlog.Event) {
	t.Helper()
	var out []byte
	for _, event := range events {
		out = append(out, mustJSON(t, event)...)
		out = append(out, '\n')
	}
	if err := os.WriteFile(p.Path(filepath.Join(project.ReviewsDir, "decisions.jsonl")), out, 0o644); err != nil {
		t.Fatal(err)
	}
}
