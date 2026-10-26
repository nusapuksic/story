package store_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/store"
)

func TestRebuildRestoresScenesAndCardsFromJSONL(t *testing.T) {
	p, p1, p2, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-01",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p1,
			"ordinal":         1,
			"boundary_source": "explicit",
			"status":          "generated",
		},
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-02",
			"chapter_id":      "ch-0001",
			"paragraph_start": p2,
			"paragraph_end":   p3,
			"ordinal":         2,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  2,
			"committed_at": "2024-01-01T00:00:00Z",
		},
		map[string]any{
			"record_type": "scene_card",
			"scene_id":    "sc-01",
			"title":       "Mara hides the letter",
			"summary":     "She hides the letter.",
			"evidence":    []string{p1},
			"generation": map[string]any{
				"run_id":         "compile-1",
				"model":          "test-model",
				"prompt_version": "scene-extraction-v1",
			},
			"status": "generated",
		},
		map[string]any{
			"record_type": "scene_card",
			"scene_id":    "sc-02",
			"title":       "Sunrise",
			"summary":     "Dawn rises.",
			"evidence":    []string{p2, p3},
			"generation": map[string]any{
				"run_id":         "compile-1",
				"model":          "test-model",
				"prompt_version": "scene-extraction-v1",
			},
			"status": "generated",
		},
	})

	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}

	before := readSceneSnapshot(t, p)
	if before.scenes != 2 || before.cards != 2 {
		t.Fatalf("counts before delete = (%d, %d), want (2, 2)", before.scenes, before.cards)
	}
	if len(before.searchIDs) != 1 || before.searchIDs[0] != "sc-01" {
		t.Fatalf("search before delete = %v, want [sc-01]", before.searchIDs)
	}

	if err := os.Remove(p.Path(project.IndexPath)); err != nil {
		t.Fatalf("remove index: %v", err)
	}
	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild after delete: %v", err)
	}

	after := readSceneSnapshot(t, p)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("snapshot mismatch after rebuild\ngot:  %+v\nwant: %+v", after, before)
	}
}

func TestRebuildDerivesSceneCardEvidenceFromClaims(t *testing.T) {
	p, p1, p2, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type": "scene", "id": "sc-01", "chapter_id": "ch-0001",
			"paragraph_start": p1, "paragraph_end": p3, "ordinal": 1,
			"boundary_source": "chapter_end", "status": "generated",
		},
		map[string]any{
			"record_type": "chapter_snapshot", "chapter_id": "ch-0001",
			"scene_count": 1, "committed_at": "2024-01-01T00:00:00Z",
		},
		map[string]any{
			"record_type": "scene_card", "scene_id": "sc-01",
			"title": "Mara", "summary": "Mara acts.", "status": "generated",
			"claims": []any{
				map[string]any{"statement": "First claim", "evidence": []string{p2, p1}},
				map[string]any{"statement": "Second claim", "evidence": []string{p2, p3}},
			},
		},
	})

	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	card, err := openProjectStore(t, p).InspectSceneCard("sc-01")
	if err != nil {
		t.Fatalf("InspectSceneCard: %v", err)
	}
	if want := []string{p2, p1, p3}; !reflect.DeepEqual(card.Evidence, want) {
		t.Fatalf("derived evidence = %v, want %v", card.Evidence, want)
	}
}

func TestRebuildRejectsInvalidSceneClaimEvidence(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type": "scene", "id": "sc-01", "chapter_id": "ch-0001",
			"paragraph_start": p1, "paragraph_end": p3, "ordinal": 1,
			"boundary_source": "chapter_end", "status": "generated",
		},
		map[string]any{
			"record_type": "chapter_snapshot", "chapter_id": "ch-0001",
			"scene_count": 1, "committed_at": "2024-01-01T00:00:00Z",
		},
		map[string]any{
			"record_type": "scene_card", "scene_id": "sc-01",
			"title": "Mara", "summary": "Mara acts.", "status": "generated",
			"claims": []any{map[string]any{"statement": "Unsupported", "evidence": []string{"p-missing"}}},
		},
	})

	err := store.Rebuild(p)
	if err == nil || !strings.Contains(err.Error(), `references missing evidence paragraph "p-missing"`) {
		t.Fatalf("Rebuild error = %v, want missing claim evidence error", err)
	}
}

func TestRebuildRestoresSummariesFromJSONL(t *testing.T) {
	p, p1, _, _ := newProjectWithChapter(t)
	writeSummariesJSONL(t, p, []any{
		map[string]any{
			"record_type":   "chapter_summary",
			"chapter_id":    "ch-0001",
			"chapter_title": "Chapter One",
			"summary":       "Mara hides the letter and chooses silence.",
			"themes":        []string{"secrecy"},
			"unresolved":    []string{"Who sent the letter?"},
			"evidence":      []string{p1},
			"generation": map[string]any{
				"run_id":         "compile-summary-test",
				"model":          "test-model",
				"prompt_version": "chapter-summary-v1",
				"generated_at":   "2026-01-01T00:00:00Z",
			},
			"status": "generated",
		},
		map[string]any{
			"record_type":    "book_summary",
			"summary":        "A story about secrecy and memory.",
			"themes":         []string{"memory"},
			"evidence":       []string{"ch-0001"},
			"source_records": []string{"ch-0001"},
			"generation": map[string]any{
				"run_id":         "compile-summary-test",
				"model":          "test-model",
				"prompt_version": "book-summary-v1",
				"generated_at":   "2026-01-01T00:00:00Z",
			},
			"status": "generated",
		},
	})

	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	st := openProjectStore(t, p)
	summaries, chapterSummaries, bookSummaries, err := st.SummaryCounts()
	if err != nil {
		t.Fatalf("SummaryCounts: %v", err)
	}
	if summaries != 2 || chapterSummaries != 1 || bookSummaries != 1 {
		t.Fatalf("summary counts = (%d, %d, %d), want (2, 1, 1)", summaries, chapterSummaries, bookSummaries)
	}
	chapter, err := st.InspectSummary("ch-0001")
	if err != nil {
		t.Fatalf("InspectSummary chapter: %v", err)
	}
	if chapter.RecordID != "chapter_summary:ch-0001" || chapter.Summary != "Mara hides the letter and chooses silence." {
		t.Fatalf("chapter summary = %#v", chapter)
	}
	book, err := st.InspectSummary("book")
	if err != nil {
		t.Fatalf("InspectSummary book: %v", err)
	}
	if book.RecordID != "book_summary" {
		t.Fatalf("book summary record_id = %q, want book_summary", book.RecordID)
	}
	found, err := st.SearchSummaries("chooses silence", "", 10)
	if err != nil {
		t.Fatalf("SearchSummaries: %v", err)
	}
	if len(found) == 0 || found[0].RecordID != "chapter_summary:ch-0001" {
		t.Fatalf("summary search = %#v, want chapter_summary:ch-0001", found)
	}
}

func TestRebuildFailsOnSummaryEvidenceOutsideChapter(t *testing.T) {
	p, _, p2 := newProjectWithTwoChapters(t)
	writeSummariesJSONL(t, p, []any{
		map[string]any{
			"record_type":   "chapter_summary",
			"chapter_id":    "ch-0001",
			"chapter_title": "Chapter One",
			"summary":       "Chapter one claims evidence from chapter two.",
			"evidence":      []string{p2},
			"generation": map[string]any{
				"run_id":         "compile-summary-test",
				"model":          "test-model",
				"prompt_version": "chapter-summary-v1",
			},
			"status": "generated",
		},
	})

	err := store.Rebuild(p)
	if err == nil || !strings.Contains(err.Error(), "is in chapter ch-0002") {
		t.Fatalf("Rebuild error = %v, want cross-chapter summary evidence error", err)
	}
}
func TestRebuildScenesJSONLAbsent(t *testing.T) {
	p, _, _, _ := newProjectWithChapter(t)
	if err := os.Remove(p.Path(filepath.Join(project.ModelDir, "scenes.jsonl"))); err != nil {
		t.Fatalf("remove scenes.jsonl: %v", err)
	}
	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	st := openProjectStore(t, p)
	scenes, cards, err := st.SceneCounts()
	if err != nil {
		t.Fatalf("SceneCounts: %v", err)
	}
	if scenes != 0 || cards != 0 {
		t.Fatalf("counts = (%d, %d), want (0, 0)", scenes, cards)
	}
}

func TestRebuildFailsOnMalformedScenesJSONL(t *testing.T) {
	p, _, _, _ := newProjectWithChapter(t)
	writeScenesLines(t, p, `{"record_type":"scene","id":"sc-01"`, `}`)

	err := store.Rebuild(p)
	if err == nil || !strings.Contains(err.Error(), "malformed json") {
		t.Fatalf("Rebuild error = %v, want malformed json error", err)
	}
}

func TestRebuildRestoresEntitiesAndOccurrencesFromSnapshot(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	sceneID := writeEntitySceneJSONL(t, p, p1, p3)
	writeEntitiesJSONL(t, p, []any{
		entityJSONLTestRecord("entity-1", "Mara", "ch-0001", sceneID),
		map[string]any{
			"record_type":      "entity_snapshot",
			"chapter_id":       "ch-0001",
			"entity_count":     1,
			"occurrence_count": 1,
			"committed_at":     "2024-01-01T00:00:00Z",
		},
	})
	writeOccurrencesJSONL(t, p, []any{occurrenceJSONLTestRecord("entity-1", "ch-0001", sceneID, "Mara")})

	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	st := openProjectStore(t, p)
	entities, occurrences, err := st.EntityCounts()
	if err != nil {
		t.Fatalf("EntityCounts: %v", err)
	}
	if entities != 1 || occurrences != 1 {
		t.Fatalf("entity counts = (%d, %d), want (1, 1)", entities, occurrences)
	}
	committed, err := st.IsEntitySnapshotCommitted("ch-0001")
	if err != nil {
		t.Fatalf("IsEntitySnapshotCommitted: %v", err)
	}
	if !committed {
		t.Fatal("entity snapshot should be marked committed")
	}
}

func TestRebuildIgnoresSupersededEntityWithMissingHistoricalScene(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	activeScene := writeEntitySceneJSONL(t, p, p1, p3)
	writeEntitiesJSONL(t, p, []any{
		entityJSONLTestRecord("entity-old", "Mara", "ch-0001", "sc-superseded"),
		map[string]any{"record_type": "entity_snapshot", "chapter_id": "ch-0001", "entity_count": 1, "occurrence_count": 1, "committed_at": "2024-01-01T00:00:00Z"},
		entityJSONLTestRecord("entity-current", "Mara", "ch-0001", activeScene),
		map[string]any{"record_type": "entity_snapshot", "chapter_id": "ch-0001", "entity_count": 1, "occurrence_count": 1, "committed_at": "2024-01-02T00:00:00Z"},
	})
	writeOccurrencesJSONL(t, p, []any{
		occurrenceJSONLTestRecord("entity-old", "ch-0001", "sc-superseded", "Mara"),
		occurrenceJSONLTestRecord("entity-current", "ch-0001", activeScene, "Mara"),
	})
	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild with historical entity: %v", err)
	}
	st := openProjectStore(t, p)
	entities, occurrences, err := st.EntityCounts()
	if err != nil || entities != 1 || occurrences != 1 {
		t.Fatalf("counts = %d entities, %d occurrences, %v", entities, occurrences, err)
	}
	if _, err := st.InspectEntity("entity-current"); err != nil {
		t.Fatalf("current entity missing: %v", err)
	}
}

func TestRebuildIgnoresMentionEraEntitiesJSONL(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	writeEntitySceneJSONL(t, p, p1, p3)
	writeEntitiesJSONL(t, p, []any{
		map[string]any{
			"record_type":    "entity",
			"id":             "entity-old",
			"type":           "character",
			"canonical_name": "Mara",
			"aliases":        []string{"Mara"},
			"evidence":       []string{p1},
			"generation": map[string]any{
				"run_id":         "compile-entities-old",
				"model":          "test-model",
				"prompt_version": "entity-extraction-v1",
			},
			"status": "generated",
		},
		map[string]any{
			"record_type":   "entity_snapshot",
			"chapter_id":    "ch-0001",
			"entity_count":  1,
			"mention_count": 0,
			"committed_at":  "2024-01-01T00:00:00Z",
		},
	})

	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	st := openProjectStore(t, p)
	entities, occurrences, err := st.EntityCounts()
	if err != nil {
		t.Fatalf("EntityCounts: %v", err)
	}
	if entities != 0 || occurrences != 0 {
		t.Fatalf("legacy entity records were indexed: (%d, %d), want (0, 0)", entities, occurrences)
	}
	committed, err := st.IsEntitySnapshotCommitted("ch-0001")
	if err != nil {
		t.Fatalf("IsEntitySnapshotCommitted: %v", err)
	}
	if committed {
		t.Fatal("legacy mention-era entity snapshot should not be marked committed")
	}
}

func TestRebuildDiscardsEntitiesWithoutSnapshot(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	sceneID := writeEntitySceneJSONL(t, p, p1, p3)
	writeEntitiesJSONL(t, p, []any{entityJSONLTestRecord("entity-partial", "Mara", "ch-0001", sceneID)})
	writeOccurrencesJSONL(t, p, []any{occurrenceJSONLTestRecord("entity-partial", "ch-0001", sceneID, "Mara")})

	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	st := openProjectStore(t, p)
	entities, occurrences, err := st.EntityCounts()
	if err != nil {
		t.Fatalf("EntityCounts: %v", err)
	}
	if entities != 0 || occurrences != 0 {
		t.Fatalf("uncommitted entity batch was indexed: (%d, %d)", entities, occurrences)
	}
	committed, err := st.IsEntitySnapshotCommitted("ch-0001")
	if err != nil {
		t.Fatalf("IsEntitySnapshotCommitted: %v", err)
	}
	if committed {
		t.Fatal("entity snapshot should not be committed without marker")
	}
}

func TestRebuildFailsOnEntitySnapshotEntityCountMismatch(t *testing.T) {
	p, _, _, _ := newProjectWithChapter(t)
	writeEntitiesJSONL(t, p, []any{
		map[string]any{
			"record_type":      "entity_snapshot",
			"chapter_id":       "ch-0001",
			"entity_count":     1,
			"occurrence_count": 0,
			"committed_at":     "2024-01-01T00:00:00Z",
		},
	})

	err := store.Rebuild(p)
	if err == nil || !strings.Contains(err.Error(), "entity_count mismatch") {
		t.Fatalf("Rebuild error = %v, want entity_count mismatch", err)
	}
}

func TestRebuildFailsOnEntitySnapshotOccurrenceCountMismatch(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	sceneID := writeEntitySceneJSONL(t, p, p1, p3)
	writeEntitiesJSONL(t, p, []any{
		entityJSONLTestRecord("entity-1", "Mara", "ch-0001", sceneID),
		map[string]any{
			"record_type":      "entity_snapshot",
			"chapter_id":       "ch-0001",
			"entity_count":     1,
			"occurrence_count": 1,
			"committed_at":     "2024-01-01T00:00:00Z",
		},
	})

	err := store.Rebuild(p)
	if err == nil || !strings.Contains(err.Error(), "occurrence_count mismatch") {
		t.Fatalf("Rebuild error = %v, want occurrence_count mismatch", err)
	}
}

func TestRebuildFailsOnMissingSceneParagraph(t *testing.T) {
	p, _, _, _ := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-01",
			"chapter_id":      "ch-0001",
			"paragraph_start": "p-missing",
			"paragraph_end":   "p-missing",
			"ordinal":         1,
			"boundary_source": "explicit",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  1,
			"committed_at": "2024-01-01T00:00:00Z",
		},
	})
	err := store.Rebuild(p)
	if err == nil || !strings.Contains(err.Error(), "missing paragraph_start") {
		t.Fatalf("Rebuild error = %v, want missing paragraph_start", err)
	}
}

func TestRebuildFailsOnMissingSceneForCard(t *testing.T) {
	p, p1, _, _ := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type": "scene_card",
			"scene_id":    "sc-missing",
			"title":       "Missing scene",
			"summary":     "This should fail.",
			"evidence":    []string{p1},
			"generation": map[string]any{
				"run_id":         "compile-1",
				"model":          "test-model",
				"prompt_version": "scene-extraction-v1",
			},
			"status": "generated",
		},
	})
	err := store.Rebuild(p)
	if err == nil || !strings.Contains(err.Error(), "references missing scene") {
		t.Fatalf("Rebuild error = %v, want missing scene error", err)
	}
}

func TestRebuildUsesLatestReplacementSnapshot(t *testing.T) {
	p, p1, p2, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		// First compile run: one scene covering the full chapter.
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-old",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p3,
			"ordinal":         1,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  1,
			"committed_at": "2024-01-01T00:00:00Z",
		},
		map[string]any{
			"record_type": "scene_card",
			"scene_id":    "sc-old",
			"title":       "Old card",
			"summary":     "Old summary",
			"evidence":    []string{p1},
			"generation": map[string]any{
				"run_id":         "compile-old",
				"model":          "test-model",
				"prompt_version": "scene-extraction-v1",
			},
			"status": "generated",
		},
		// Second compile run: new scene replaces old via ordinal==1 reset + new snapshot.
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-new",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p3,
			"ordinal":         1,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  1,
			"committed_at": "2024-01-02T00:00:00Z",
		},
		map[string]any{
			"record_type": "scene_card",
			"scene_id":    "sc-new",
			"title":       "New card",
			"summary":     "New summary",
			"evidence":    []string{p2},
			"generation": map[string]any{
				"run_id":         "compile-new",
				"model":          "test-model",
				"prompt_version": "scene-extraction-v1",
			},
			"status": "generated",
		},
	})

	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	st := openProjectStore(t, p)
	scenes, err := st.AllScenes()
	if err != nil {
		t.Fatalf("AllScenes: %v", err)
	}
	if len(scenes) != 1 || scenes[0].ID != "sc-new" {
		t.Fatalf("active scenes = %+v, want only sc-new", scenes)
	}
	card, err := st.InspectSceneCard("sc-new")
	if err != nil {
		t.Fatalf("InspectSceneCard(sc-new): %v", err)
	}
	if card.Title != "New card" {
		t.Fatalf("card title = %q, want New card", card.Title)
	}
	if _, err := st.InspectSceneCard("sc-old"); err == nil {
		t.Fatal("expected old scene card to be superseded")
	}
}

// TestRebuildFailsOnEmptyCommittedSnapshotForNonEmptyChapter verifies that an
// empty committed snapshot for a chapter that contains paragraphs is rejected.
// Previously the empty-snapshot path was silently skipped, bypassing partition
// validation (issue #10).
func TestRebuildFailsOnEmptyCommittedSnapshotForNonEmptyChapter(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-old",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p3,
			"ordinal":         1,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  1,
			"committed_at": "2024-01-01T00:00:00Z",
		},
		// Second snapshot commits 0 scenes, but the chapter still has paragraphs.
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  0,
			"committed_at": "2024-01-02T00:00:00Z",
		},
	})

	err := store.Rebuild(p)
	if err == nil || !strings.Contains(err.Error(), "no committed scenes") {
		t.Fatalf("Rebuild error = %v, want 'no committed scenes' error", err)
	}
}

// TestRebuildEmptyCommittedSnapshotForEmptyChapterSucceeds verifies that an
// empty committed snapshot is valid for a chapter that has no paragraphs.
func TestRebuildEmptyCommittedSnapshotForEmptyChapterSucceeds(t *testing.T) {
	p := newProjectWithEmptyChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  0,
			"committed_at": "2024-01-01T00:00:00Z",
		},
	})

	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}

	st := openProjectStore(t, p)
	scenes, cards, err := st.SceneCounts()
	if err != nil {
		t.Fatalf("SceneCounts: %v", err)
	}
	if scenes != 0 || cards != 0 {
		t.Fatalf("counts = (%d, %d), want (0, 0)", scenes, cards)
	}
	committed, err := st.IsChapterSnapshotCommitted("ch-0001")
	if err != nil {
		t.Fatalf("IsChapterSnapshotCommitted: %v", err)
	}
	if !committed {
		t.Fatal("chapter should be marked committed after an empty snapshot for an empty chapter")
	}
}

func TestRebuildFailsOnSnapshotSceneCountMismatch(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-one",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p3,
			"ordinal":         1,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  2,
			"committed_at": "2024-01-01T00:00:00Z",
		},
	})

	err := store.Rebuild(p)
	if err == nil || !strings.Contains(err.Error(), "scene_count mismatch") {
		t.Fatalf("Rebuild error = %v, want scene_count mismatch", err)
	}
}

func TestRebuildFailsOnSceneOrdinalGap(t *testing.T) {
	p, p1, p2, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-1",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p1,
			"ordinal":         1,
			"boundary_source": "explicit",
			"status":          "generated",
		},
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-2",
			"chapter_id":      "ch-0001",
			"paragraph_start": p2,
			"paragraph_end":   p3,
			"ordinal":         3,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  2,
			"committed_at": "2024-01-01T00:00:00Z",
		},
	})

	err := store.Rebuild(p)
	if err == nil || !strings.Contains(err.Error(), "expected 2") {
		t.Fatalf("Rebuild error = %v, want ordinal sequence error", err)
	}
}

func TestRebuildFailsOnSceneOrdinalStartingAtTwo(t *testing.T) {
	p, p1, p2, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-1",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p1,
			"ordinal":         2,
			"boundary_source": "explicit",
			"status":          "generated",
		},
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-2",
			"chapter_id":      "ch-0001",
			"paragraph_start": p2,
			"paragraph_end":   p3,
			"ordinal":         3,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  2,
			"committed_at": "2024-01-01T00:00:00Z",
		},
	})

	err := store.Rebuild(p)
	if err == nil || !strings.Contains(err.Error(), "expected 1") {
		t.Fatalf("Rebuild error = %v, want ordinal sequence starting at 1 error", err)
	}
}

func TestRebuildCompleteSnapshotSurvivesInterruptedReplacement(t *testing.T) {
	p, p1, p2, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-old-1",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p1,
			"ordinal":         1,
			"boundary_source": "explicit",
			"status":          "generated",
		},
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-old-2",
			"chapter_id":      "ch-0001",
			"paragraph_start": p2,
			"paragraph_end":   p3,
			"ordinal":         2,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  2,
			"committed_at": "2024-01-01T00:00:00Z",
		},
		// Replacement starts but is interrupted before chapter_snapshot.
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-new-partial",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p2,
			"ordinal":         1,
			"boundary_source": "explicit",
			"status":          "generated",
		},
	})

	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}

	st := openProjectStore(t, p)
	allScenes, err := st.AllScenes()
	if err != nil {
		t.Fatalf("AllScenes: %v", err)
	}
	if len(allScenes) != 2 {
		t.Fatalf("want 2 scenes from last committed snapshot, got %d", len(allScenes))
	}
	if allScenes[0].ID != "sc-old-1" || allScenes[1].ID != "sc-old-2" {
		t.Fatalf("active scenes = %+v, want [sc-old-1 sc-old-2]", allScenes)
	}
}

func TestRebuildFailureKeepsExistingIndex(t *testing.T) {
	p, p1, p2, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-keep",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p3,
			"ordinal":         1,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  1,
			"committed_at": "2024-01-01T00:00:00Z",
		},
	})
	_ = p2 // used via p1..p3 coverage
	if err := store.Rebuild(p); err != nil {
		t.Fatalf("initial Rebuild: %v", err)
	}

	writeScenesLines(t, p, `{"record_type":"scene","id":"sc-bad"`)
	if err := store.Rebuild(p); err == nil {
		t.Fatal("expected rebuild to fail")
	}

	st := openProjectStore(t, p)
	scenes, cards, err := st.SceneCounts()
	if err != nil {
		t.Fatalf("SceneCounts: %v", err)
	}
	if scenes != 1 || cards != 0 {
		t.Fatalf("counts after failed rebuild = (%d, %d), want (1, 0)", scenes, cards)
	}
	if _, err := st.InspectScene("sc-keep"); err != nil {
		t.Fatalf("expected previous index content to remain: %v", err)
	}
}

// TestIncompleteJSONLSnapshotIsDiscarded verifies that scene records without a
// following chapter_snapshot record are not loaded into the index.
func TestIncompleteJSONLSnapshotIsDiscarded(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	// Write scenes for ch-0001 WITHOUT a chapter_snapshot record.
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-incomplete",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p3,
			"ordinal":         1,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		// No chapter_snapshot: this represents an interrupted compile.
	})
	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	st := openProjectStore(t, p)
	scenes, cards, err := st.SceneCounts()
	if err != nil {
		t.Fatalf("SceneCounts: %v", err)
	}
	if scenes != 0 || cards != 0 {
		t.Errorf("incomplete snapshot should produce no scenes/cards; got (%d, %d)", scenes, cards)
	}
}

// TestExplicitChapterSnapshotCommitted verifies that scenes followed by a
// chapter_snapshot record are loaded and marked committed in the index.
func TestExplicitChapterSnapshotCommitted(t *testing.T) {
	p, p1, _, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-full",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p3,
			"ordinal":         1,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  1,
			"committed_at": "2024-06-01T12:00:00Z",
		},
	})
	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	st := openProjectStore(t, p)
	scenes, _, err := st.SceneCounts()
	if err != nil {
		t.Fatalf("SceneCounts: %v", err)
	}
	if scenes != 1 {
		t.Errorf("expected 1 committed scene, got %d", scenes)
	}
	committed, err := st.IsChapterSnapshotCommitted("ch-0001")
	if err != nil {
		t.Fatalf("IsChapterSnapshotCommitted: %v", err)
	}
	if !committed {
		t.Error("chapter_scene_snapshots should mark ch-0001 as committed after rebuild")
	}
}

// TestInterruptedJSONLSnapshotDoesNotCorruptSubsequentCompleteRun verifies that
// scenes from an interrupted first run are discarded when a complete second run
// (with chapter_snapshot) follows in the same JSONL file.
func TestInterruptedJSONLSnapshotDoesNotCorruptSubsequentCompleteRun(t *testing.T) {
	p, p1, p2, p3 := newProjectWithChapter(t)
	writeScenesJSONL(t, p, []any{
		// First run (interrupted): only ordinal=1, no chapter_snapshot.
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-partial",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p1,
			"ordinal":         1,
			"boundary_source": "explicit",
			"status":          "generated",
		},
		// Second run (complete): ordinal=1 resets the pending buffer.
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-a",
			"chapter_id":      "ch-0001",
			"paragraph_start": p1,
			"paragraph_end":   p1,
			"ordinal":         1,
			"boundary_source": "explicit",
			"status":          "generated",
		},
		map[string]any{
			"record_type":     "scene",
			"id":              "sc-b",
			"chapter_id":      "ch-0001",
			"paragraph_start": p2,
			"paragraph_end":   p3,
			"ordinal":         2,
			"boundary_source": "chapter_end",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  2,
			"committed_at": "2024-06-02T00:00:00Z",
		},
	})
	if err := store.Rebuild(p); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	st := openProjectStore(t, p)
	allScenes, err := st.AllScenes()
	if err != nil {
		t.Fatalf("AllScenes: %v", err)
	}
	if len(allScenes) != 2 {
		t.Fatalf("want 2 scenes from complete run, got %d", len(allScenes))
	}
	for _, sc := range allScenes {
		if sc.ID == "sc-partial" {
			t.Error("partial scene from interrupted run should not appear in index")
		}
	}
}

func newProjectWithChapter(t *testing.T) (*project.Project, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	p, err := project.Init(dir, project.InitOptions{Title: "Test", Language: "en"})
	if err != nil {
		t.Fatalf("project.Init: %v", err)
	}

	p1 := "p-0001"
	p2 := "p-0002"
	p3 := "p-0003"
	ch := &manuscript.Chapter{
		ID:        "ch-0001",
		Order:     1,
		Title:     "Chapter One",
		File:      "chapters/ch-0001.md",
		SourceKey: "01-chapter-one.md",
		Blocks: []manuscript.Block{
			{Type: manuscript.BlockParagraph, ParagraphID: p1, Text: "Mara receives a letter."},
			{Type: manuscript.BlockParagraph, ParagraphID: p2, Text: "She hides it."},
			{Type: manuscript.BlockParagraph, ParagraphID: p3, Text: "Morning arrives."},
		},
	}
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), ch); err != nil {
		t.Fatalf("WriteChapter: %v", err)
	}
	toc := manuscript.TOC{
		Version: 1,
		Chapters: []manuscript.TOCEntry{
			{ID: ch.ID, Order: ch.Order, Title: ch.Title, File: ch.File, SourceKey: ch.SourceKey},
		},
	}
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
		t.Fatalf("SaveTOC: %v", err)
	}
	persistDurableBaseline(t, p, []*manuscript.Chapter{ch})
	return p, p1, p2, p3
}

func newProjectWithTwoChapters(t *testing.T) (*project.Project, string, string) {
	t.Helper()
	dir := t.TempDir()
	p, err := project.Init(dir, project.InitOptions{Title: "Test", Language: "en"})
	if err != nil {
		t.Fatalf("project.Init: %v", err)
	}

	chapters := []*manuscript.Chapter{
		{
			ID:        "ch-0001",
			Order:     1,
			Title:     "Chapter One",
			File:      "chapters/ch-0001.md",
			SourceKey: "01-chapter-one.md",
			Blocks: []manuscript.Block{
				{Type: manuscript.BlockParagraph, ParagraphID: "p-0001", Text: "Mara receives a letter."},
			},
		},
		{
			ID:        "ch-0002",
			Order:     2,
			Title:     "Chapter Two",
			File:      "chapters/ch-0002.md",
			SourceKey: "02-chapter-two.md",
			Blocks: []manuscript.Block{
				{Type: manuscript.BlockParagraph, ParagraphID: "p-0002", Text: "Elias burns the map."},
			},
		},
	}
	for _, ch := range chapters {
		if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), ch); err != nil {
			t.Fatalf("WriteChapter: %v", err)
		}
	}
	toc := manuscript.TOC{Version: 1}
	for _, ch := range chapters {
		toc.Chapters = append(toc.Chapters, manuscript.TOCEntry{ID: ch.ID, Order: ch.Order, Title: ch.Title, File: ch.File, SourceKey: ch.SourceKey})
	}
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
		t.Fatalf("SaveTOC: %v", err)
	}
	persistDurableBaseline(t, p, chapters)
	return p, "p-0001", "p-0002"
}

// newProjectWithEmptyChapter creates a minimal test project containing one
// chapter that has no paragraph blocks.
func newProjectWithEmptyChapter(t *testing.T) *project.Project {
	t.Helper()
	dir := t.TempDir()
	p, err := project.Init(dir, project.InitOptions{Title: "Test", Language: "en"})
	if err != nil {
		t.Fatalf("project.Init: %v", err)
	}
	ch := &manuscript.Chapter{
		ID:        "ch-0001",
		Order:     1,
		Title:     "Empty Chapter",
		File:      "chapters/ch-0001.md",
		SourceKey: "01-empty.md",
		Blocks:    nil,
	}
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), ch); err != nil {
		t.Fatalf("WriteChapter: %v", err)
	}
	toc := manuscript.TOC{
		Version: 1,
		Chapters: []manuscript.TOCEntry{
			{ID: ch.ID, Order: ch.Order, Title: ch.Title, File: ch.File, SourceKey: ch.SourceKey},
		},
	}
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
		t.Fatalf("SaveTOC: %v", err)
	}
	persistDurableBaseline(t, p, []*manuscript.Chapter{ch})
	return p
}

func persistDurableBaseline(t *testing.T, p *project.Project, chapters []*manuscript.Chapter) {
	t.Helper()
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatalf("open durable repository: %v", err)
	}
	defer repo.Close()
	if err := repo.StoreBaseline(chapters); err != nil {
		t.Fatalf("store durable baseline: %v", err)
	}
}

func writeEntitiesJSONL(t *testing.T, p *project.Project, records []any) {
	t.Helper()
	writeJSONLLines(t, p.Path(filepath.Join(project.ModelDir, "entities.jsonl")), records, "entity")
}

func writeOccurrencesJSONL(t *testing.T, p *project.Project, records []any) {
	t.Helper()
	writeJSONLLines(t, p.Path(filepath.Join(project.ModelDir, "occurrences.jsonl")), records, "occurrence")
}

func writeSummariesJSONL(t *testing.T, p *project.Project, records []any) {
	t.Helper()
	writeJSONLLines(t, p.Path(filepath.Join(project.ModelDir, "summaries.jsonl")), records, "summary")
}

func writeEntitySceneJSONL(t *testing.T, p *project.Project, paragraphStartID, paragraphEndID string) string {
	t.Helper()
	sceneID := "sc-entity"
	writeScenesJSONL(t, p, []any{
		map[string]any{
			"record_type":     "scene",
			"id":              sceneID,
			"chapter_id":      "ch-0001",
			"paragraph_start": paragraphStartID,
			"paragraph_end":   paragraphEndID,
			"ordinal":         1,
			"boundary_source": "explicit",
			"status":          "generated",
		},
		map[string]any{
			"record_type":  "chapter_snapshot",
			"chapter_id":   "ch-0001",
			"scene_count":  1,
			"committed_at": "2024-01-01T00:00:00Z",
		},
	})
	return sceneID
}

func writeJSONLLines(t *testing.T, path string, records []any, label string) {
	t.Helper()
	var lines []string
	for _, rec := range records {
		b, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal %s record: %v", label, err)
		}
		lines = append(lines, string(b))
	}
	content := ""
	for _, ln := range lines {
		content += ln + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s jsonl: %v", label, err)
	}
}

func entityJSONLTestRecord(id, name, chapterID, evidenceSceneID string) map[string]any {
	return map[string]any{
		"record_type":    "entity",
		"id":             id,
		"chapter_id":     chapterID,
		"type":           "character",
		"canonical_name": name,
		"aliases":        []string{name},
		"evidence":       []string{evidenceSceneID},
		"generation": map[string]any{
			"run_id":         "compile-entities-test",
			"model":          "test-model",
			"prompt_version": "entity-resolution-v2",
		},
		"status": "generated",
	}
}

func occurrenceJSONLTestRecord(entityID, chapterID, sceneID, surface string) map[string]any {
	return map[string]any{
		"record_type":   "occurrence",
		"entity_id":     entityID,
		"chapter_id":    chapterID,
		"scene_id":      sceneID,
		"surface_texts": []string{surface},
		"source_fields": []string{"participants"},
		"confidence":    0.95,
		"generation": map[string]any{
			"run_id":         "compile-entities-test",
			"model":          "test-model",
			"prompt_version": "entity-resolution-v2",
		},
		"status": "generated",
	}
}
func writeScenesJSONL(t *testing.T, p *project.Project, records []any) {
	t.Helper()
	var lines []string
	for _, rec := range records {
		b, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal scene record: %v", err)
		}
		lines = append(lines, string(b))
	}
	writeScenesLines(t, p, lines...)
}

func writeScenesLines(t *testing.T, p *project.Project, lines ...string) {
	t.Helper()
	content := ""
	for _, ln := range lines {
		content += ln + "\n"
	}
	if err := os.WriteFile(p.Path(filepath.Join(project.ModelDir, "scenes.jsonl")), []byte(content), 0o644); err != nil {
		t.Fatalf("write scenes.jsonl: %v", err)
	}
}

func openProjectStore(t *testing.T, p *project.Project) *store.Store {
	t.Helper()
	st, err := store.Open(p.Path(project.IndexPath))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

type sceneSnapshot struct {
	scenes    int
	cards     int
	searchIDs []string
	sceneIDs  []string
}

func readSceneSnapshot(t *testing.T, p *project.Project) sceneSnapshot {
	t.Helper()
	st, err := store.Open(p.Path(project.IndexPath))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	scenes, cards, err := st.SceneCounts()
	if err != nil {
		_ = st.Close()
		t.Fatalf("SceneCounts: %v", err)
	}
	allScenes, err := st.AllScenes()
	if err != nil {
		_ = st.Close()
		t.Fatalf("AllScenes: %v", err)
	}
	var sceneIDs []string
	for _, sc := range allScenes {
		sceneIDs = append(sceneIDs, sc.ID)
	}
	found, err := st.SearchSceneCards("hides letter", 10)
	if err != nil {
		_ = st.Close()
		t.Fatalf("SearchSceneCards: %v", err)
	}
	var searchIDs []string
	for _, card := range found {
		searchIDs = append(searchIDs, card.SceneID)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Store.Close: %v", err)
	}
	return sceneSnapshot{
		scenes:    scenes,
		cards:     cards,
		searchIDs: searchIDs,
		sceneIDs:  sceneIDs,
	}
}
