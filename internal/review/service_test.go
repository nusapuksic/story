package review

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/store"
)

func TestCardReviewPersistsAndBecomesStaleAfterForceCompile(t *testing.T) {
	p := reviewFixture(t)
	svc := Open(p)
	item, err := svc.Show("scene_card:sc-1")
	if err != nil {
		t.Fatal(err)
	}
	var edited map[string]any
	if err := json.Unmarshal(item.Base, &edited); err != nil {
		t.Fatal(err)
	}
	edited["title"] = "Mara guards the letter"
	raw, _ := json.Marshal(edited)
	draft, err := svc.Save(item.Target, raw, item.BaseHash, item.Revision, "")
	if err != nil {
		t.Fatal(err)
	}
	if draft.Status != "draft" {
		t.Fatalf("draft status = %s", draft.Status)
	}
	if _, err := svc.Decide(item.Target, "accept", item.BaseHash, item.Revision, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale revision error = %v", err)
	}
	accepted, err := svc.Decide(item.Target, "accept", draft.BaseHash, draft.Revision, "")
	if err != nil || accepted.Status != "accepted" {
		t.Fatalf("accept = %+v, %v", accepted, err)
	}
	st, err := store.Open(p.Path(project.IndexPath))
	if err != nil {
		t.Fatal(err)
	}
	card, err := st.InspectSceneCard("sc-1")
	st.Close()
	if err != nil || card.Title != "Mara guards the letter" {
		t.Fatalf("projected card = %+v, %v", card, err)
	}
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(p).Show(item.Target)
	if err != nil || reloaded.Status != "accepted" {
		t.Fatalf("reloaded = %+v, %v", reloaded, err)
	}
	appendLine(t, p.Path(filepath.Join(project.ModelDir, "scenes.jsonl")), map[string]any{"record_type": "scene_card", "scene_id": "sc-1", "title": "New model result", "summary": "Mara hides the letter.", "claims": []any{map[string]any{"statement": "Mara hides a letter.", "evidence": []string{"p-1"}}}, "generation": map[string]any{"run_id": "run-2"}, "status": "generated"})
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	stale, err := svc.Show(item.Target)
	if err != nil || !stale.Stale || stale.Status != "stale" {
		t.Fatalf("stale = %+v, %v", stale, err)
	}
	cleared, err := svc.Decide(item.Target, "undo", stale.BaseHash, stale.Revision, "Discard old approval")
	if err != nil || cleared.Stale || cleared.Status != "unreviewed" {
		t.Fatalf("clear stale review = %+v, %v", cleared, err)
	}
}

func TestCardRejectsOutOfSceneCitationWithoutAppend(t *testing.T) {
	p := reviewFixture(t)
	svc := Open(p)
	item, err := svc.Show("scene_card:sc-1")
	if err != nil {
		t.Fatal(err)
	}
	var edited map[string]any
	json.Unmarshal(item.Base, &edited)
	edited["claims"] = []any{map[string]any{"statement": "Wrong citation", "evidence": []string{"p-other"}}}
	raw, _ := json.Marshal(edited)
	if _, err := svc.Save(item.Target, raw, item.BaseHash, item.Revision, ""); err == nil {
		t.Fatal("out-of-scene citation accepted")
	}
	info, err := os.Stat(p.Path(filepath.Join(project.ReviewsDir, "decisions.jsonl")))
	if err != nil || info.Size() != 0 {
		t.Fatalf("journal changed: %v, %v", info, err)
	}
}

func TestChapterSummaryRejectsOutOfChapterEvidence(t *testing.T) {
	p := reviewFixture(t)
	appendLine(t, p.Path(filepath.Join(project.ModelDir, "summaries.jsonl")), map[string]any{"record_type": "chapter_summary", "chapter_id": "ch-0001", "chapter_title": "One", "summary": "Mara receives a letter.", "evidence": []string{"p-1"}, "generation": map[string]any{"run_id": "run-1"}, "status": "generated"})
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	svc := Open(p)
	item, err := svc.Show("chapter_summary:ch-0001")
	if err != nil {
		t.Fatal(err)
	}
	var edited map[string]any
	json.Unmarshal(item.Base, &edited)
	edited["evidence"] = []string{"p-other"}
	raw, _ := json.Marshal(edited)
	if _, err := svc.Save(item.Target, raw, item.BaseHash, item.Revision, ""); err == nil {
		t.Fatal("out-of-chapter evidence accepted")
	}
}

func TestIdentitySnapshotRejectsDuplicateMembershipAndAssignsNewGroupID(t *testing.T) {
	base := json.RawMessage(`[{"record_type":"character_identity","character_id":"char-a","source_entity_ids":["e1","e2"],"canonical_name":"Mara","generation":{},"status":"generated"}]`)
	item := Item{Target: "character_identities", Type: "character_identities", Base: base, Effective: base}
	duplicate := json.RawMessage(`[{"source_entity_ids":["e1"],"canonical_name":"Mara"},{"source_entity_ids":["e1","e2"],"canonical_name":"Another"}]`)
	if _, err := validateIdentities(item, duplicate); err == nil {
		t.Fatal("duplicate membership accepted")
	}
	split := json.RawMessage(`[{"source_entity_ids":["e1"],"canonical_name":"Mara"},{"source_entity_ids":["e2"],"canonical_name":"Elias"}]`)
	out, err := validateIdentities(item, split)
	if err != nil {
		t.Fatal(err)
	}
	var records []struct {
		CharacterID string `json:"character_id"`
	}
	if err := json.Unmarshal(out, &records); err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].CharacterID == "" || records[1].CharacterID == "" || records[0].CharacterID == records[1].CharacterID {
		t.Fatalf("code-owned split IDs = %+v", records)
	}
	item.Effective = out
	var next []map[string]any
	if err := json.Unmarshal(out, &next); err != nil {
		t.Fatal(err)
	}
	next[0]["canonical_name"] = "Renamed"
	changed, _ := json.Marshal(next)
	reedited, err := validateIdentities(item, changed)
	if err != nil {
		t.Fatalf("edit an existing draft group: %v", err)
	}
	var after []struct {
		CharacterID string `json:"character_id"`
	}
	if err := json.Unmarshal(reedited, &after); err != nil {
		t.Fatal(err)
	}
	if after[0].CharacterID != records[0].CharacterID || after[1].CharacterID != records[1].CharacterID {
		t.Fatalf("draft group IDs changed: %+v -> %+v", records, after)
	}
}

func TestLegacyEvidenceCardEditClearsGeneratedVerification(t *testing.T) {
	base := json.RawMessage(`{"record_type":"scene_card","scene_id":"sc-1","title":"Old","summary":"Old summary","evidence":["p-1"],"claims":[{"statement":"Old fact","evidence":["p-1"]}],"generation":{"run_id":"run-1"},"verification":{"needs_review":true},"status":"generated"}`)
	item := Item{Target: "scene_card:sc-1", Type: "scene_card", Base: base, Paragraphs: []Paragraph{{ID: "p-1"}}}
	var edited map[string]any
	if err := json.Unmarshal(base, &edited); err != nil {
		t.Fatal(err)
	}
	edited["title"] = "Corrected"
	delete(edited, "evidence")
	delete(edited, "verification")
	edited["pov"] = []string{}
	raw, _ := json.Marshal(edited)
	out, err := validateCard(item, raw)
	if err != nil {
		t.Fatal(err)
	}
	var effective map[string]any
	if err := json.Unmarshal(out, &effective); err != nil {
		t.Fatal(err)
	}
	if _, ok := effective["verification"]; ok {
		t.Fatalf("old verification retained: %s", out)
	}
	if _, ok := effective["evidence"]; ok {
		t.Fatalf("legacy evidence retained: %s", out)
	}
	edited["pov"] = []string{"world narrator"}
	raw, _ = json.Marshal(edited)
	if _, err := validateCard(item, raw); err != nil {
		t.Fatalf("narrator POV rejected: %v", err)
	}
}

func TestHistoricalCardCanBeSupersededByNewSceneID(t *testing.T) {
	p := reviewFixture(t)
	svc := Open(p)
	old, err := svc.Show("scene_card:sc-1")
	if err != nil {
		t.Fatal(err)
	}
	path := p.Path(filepath.Join(project.ModelDir, "scenes.jsonl"))
	appendLine(t, path, map[string]any{"record_type": "scene", "id": "sc-2", "chapter_id": "ch-0001", "paragraph_start": "p-1", "paragraph_end": "p-1", "ordinal": 1, "boundary_source": "chapter_end", "status": "generated"})
	appendLine(t, path, map[string]any{"record_type": "chapter_snapshot", "chapter_id": "ch-0001", "scene_count": 1, "committed_at": "2026-01-02T00:00:00Z"})
	appendLine(t, path, map[string]any{"record_type": "scene_card", "scene_id": "sc-2", "title": "New scene", "summary": "Mara receives the letter.", "claims": []any{map[string]any{"statement": "Mara receives a letter.", "evidence": []string{"p-1"}}}, "generation": map[string]any{"run_id": "run-2"}, "status": "generated"})
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	historical, err := svc.Show("scene_card:sc-1")
	if err != nil || !historical.Inactive {
		t.Fatalf("historical = %+v, %v", historical, err)
	}
	if _, err := svc.Save(old.Target, old.Base, old.BaseHash, old.Revision, ""); err == nil {
		t.Fatal("edited inactive card")
	}
	superseded, err := svc.Supersede(old.Target, "scene_card:sc-2", old.BaseHash, old.Revision, "")
	if err != nil || superseded.Status != "superseded" {
		t.Fatalf("supersede = %+v, %v", superseded, err)
	}
}

func reviewFixture(t *testing.T) *project.Project {
	t.Helper()
	p, err := project.Init(t.TempDir(), project.InitOptions{Title: "Review test"})
	if err != nil {
		t.Fatal(err)
	}
	chapter := &manuscript.Chapter{ID: "ch-0001", Order: 1, Title: "One", File: "chapters/ch-0001.md", SourceKey: "one.md", Blocks: []manuscript.Block{{Type: manuscript.BlockParagraph, ParagraphID: "p-1", Text: "Mara receives the letter."}}}
	if err := manuscript.WriteChapter(p.Path(project.ManuscriptDir), chapter); err != nil {
		t.Fatal(err)
	}
	// v0.2 writes clean Markdown; preserve the fixture's historical p-1
	// identity in durable storage before rebuilding the disposable index.
	repo, err := manuscriptrepo.Open(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	baselineErr := repo.StoreBaseline([]*manuscript.Chapter{chapter})
	closeErr := repo.Close()
	if baselineErr != nil {
		t.Fatal(baselineErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	toc := manuscript.TOC{Version: 1, Chapters: []manuscript.TOCEntry{{ID: chapter.ID, Order: chapter.Order, Title: chapter.Title, File: chapter.File, SourceKey: chapter.SourceKey}}}
	if err := manuscript.SaveTOC(p.Path(project.TOCPath), toc); err != nil {
		t.Fatal(err)
	}
	path := p.Path(filepath.Join(project.ModelDir, "scenes.jsonl"))
	appendLine(t, path, map[string]any{"record_type": "scene", "id": "sc-1", "chapter_id": "ch-0001", "paragraph_start": "p-1", "paragraph_end": "p-1", "ordinal": 1, "boundary_source": "chapter_end", "status": "generated"})
	appendLine(t, path, map[string]any{"record_type": "chapter_snapshot", "chapter_id": "ch-0001", "scene_count": 1, "committed_at": "2026-01-01T00:00:00Z"})
	appendLine(t, path, map[string]any{"record_type": "scene_card", "scene_id": "sc-1", "title": "Mara and the letter", "summary": "Mara receives the letter.", "claims": []any{map[string]any{"statement": "Mara receives a letter.", "evidence": []string{"p-1"}}}, "generation": map[string]any{"run_id": "run-1"}, "status": "generated"})
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	return p
}

func appendLine(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
