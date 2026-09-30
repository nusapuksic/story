package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
)

// ApplyReviews overlays the author journal onto a freshly built model index.
// Generated records remain in their JSONL files; this index is disposable.
func (s *Store) ApplyReviews(p *project.Project) error {
	path := p.Path(filepath.Join(project.ReviewsDir, "decisions.jsonl"))
	events, err := reviewlog.Load(path)
	if err != nil {
		return fmt.Errorf("project reviews: %w", err)
	}
	if len(events) == 0 {
		return nil
	}

	cards, err := s.AllSceneCards()
	if err != nil {
		return err
	}
	cardChanges := map[string]time.Time{}
	for _, card := range cards {
		if projectedReviewStatus(card.Status) {
			continue
		}
		target := "scene_card:" + card.SceneID
		hash, err := reviewlog.Hash(json.RawMessage(card.RawJSON))
		if err != nil {
			return fmt.Errorf("review base %s: %w", target, err)
		}
		state, err := reviewlog.Resolve(events, target, hash)
		if err != nil {
			return fmt.Errorf("replay review %s: %w", target, err)
		}
		if state.LastEvent == nil {
			continue
		}
		if len(state.Replacement) > 0 && !state.Stale {
			scene, err := s.InspectScene(card.SceneID)
			if err != nil {
				return err
			}
			changedAt, err := latestDraftTime(events, target, hash)
			if err != nil {
				return err
			}
			if changedAt.After(cardChanges[scene.ChapterID]) {
				cardChanges[scene.ChapterID] = changedAt
			}
			var rec sceneCardJSONLRecord
			if err := json.Unmarshal(state.Replacement, &rec); err != nil {
				return fmt.Errorf("review replacement %s: %w", target, err)
			}
			if rec.RecordType != "scene_card" || rec.SceneID != card.SceneID || strings.TrimSpace(rec.Title) == "" || strings.TrimSpace(rec.Summary) == "" {
				return fmt.Errorf("review replacement %s: invalid card type, ID, title, or summary", target)
			}
			card.Title, card.Summary = rec.Title, rec.Summary
			card.Evidence = cardEvidence(rec)
			for _, pid := range card.Evidence {
				if err := s.validateCardEvidence(card.SceneID, pid); err != nil {
					return fmt.Errorf("review replacement %s: %w", target, err)
				}
			}
			card.RawJSON = string(state.Replacement)
		}
		if state.Status != "unreviewed" {
			card.Status = state.Status
		}
		if err := s.InsertSceneCard(card); err != nil {
			return fmt.Errorf("project review %s: %w", target, err)
		}
	}

	summaries, err := s.SummaryRowsForChapter("")
	if err != nil {
		return err
	}
	chapterIDs, paragraphChapterByID, err := s.summaryReplayRefs()
	if err != nil {
		return err
	}
	effectiveSummaries := map[string]SummaryRow{}
	summaryChanges := map[string]time.Time{}
	for _, summary := range summaries {
		if projectedReviewStatus(summary.Status) {
			effectiveSummaries[summary.RecordID] = summary
			continue
		}
		target := summary.RecordID
		hash, err := reviewlog.Hash(json.RawMessage(summary.RawJSON))
		if err != nil {
			return fmt.Errorf("review base %s: %w", target, err)
		}
		state, err := reviewlog.Resolve(events, target, hash)
		if err != nil {
			return fmt.Errorf("replay review %s: %w", target, err)
		}
		if state.LastEvent != nil && len(state.Replacement) > 0 && !state.Stale {
			changedAt, err := latestDraftTime(events, target, hash)
			if err != nil {
				return err
			}
			summaryChanges[target] = changedAt
			var rec summaryJSONLRecord
			if err := json.Unmarshal(state.Replacement, &rec); err != nil {
				return fmt.Errorf("review replacement %s: %w", target, err)
			}
			if SummaryRecordID(rec.RecordType, rec.ChapterID) != target {
				return fmt.Errorf("review replacement %s: changed summary target", target)
			}
			updated, err := summaryRowFromJSONL(path, 0, rec, string(state.Replacement), chapterIDs, paragraphChapterByID)
			if err != nil {
				return err
			}
			summary = updated
		}
		if state.LastEvent != nil && state.Status != "unreviewed" {
			summary.Status = state.Status
		}
		effectiveSummaries[target] = summary
		if err := s.InsertSummary(summary); err != nil {
			return fmt.Errorf("project review %s: %w", target, err)
		}
	}
	// A reviewed source correction invalidates older derived summaries. A newer
	// generated or reviewed summary is fresh against that correction.
	bookNeedsRefresh := false
	for id, summary := range effectiveSummaries {
		if summary.RecordType != "chapter_summary" {
			continue
		}
		freshAt := summaryFreshAt(summary, summaryChanges[id])
		if changedAt := cardChanges[summary.ChapterID]; !changedAt.IsZero() && !freshAt.After(changedAt) {
			summary.Status = "stale"
			effectiveSummaries[id] = summary
			if err := s.InsertSummary(summary); err != nil {
				return err
			}
			bookNeedsRefresh = true
		}
	}
	if book, ok := effectiveSummaries["book_summary"]; ok {
		bookFreshAt := summaryFreshAt(book, summaryChanges["book_summary"])
		for id, summary := range effectiveSummaries {
			if summary.RecordType != "chapter_summary" {
				continue
			}
			if summary.Status == "stale" {
				bookNeedsRefresh = true
			}
			if changedAt := summaryChanges[id]; !changedAt.IsZero() && !bookFreshAt.After(changedAt) {
				bookNeedsRefresh = true
			}
		}
		identityHash, err := latestIdentityBaseHash(p.Path(filepath.Join(project.ModelDir, "character_identities.jsonl")))
		if err != nil {
			return err
		}
		if identityHash != "" {
			identityState, err := reviewlog.Resolve(events, "character_identities", identityHash)
			if err != nil {
				return err
			}
			if !identityState.Stale && len(identityState.Replacement) > 0 {
				changedAt, err := latestDraftTime(events, "character_identities", identityHash)
				if err != nil {
					return err
				}
				if !bookFreshAt.After(changedAt) {
					bookNeedsRefresh = true
				}
			}
		}
		if bookNeedsRefresh {
			book.Status = "stale"
			if err := s.InsertSummary(book); err != nil {
				return err
			}
		}
	}
	return nil
}

func projectedReviewStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "draft", "accepted", "rejected", "stale", "superseded":
		return true
	default:
		return false
	}
}

// The identity service hashes the JSON array of records in the latest
// committed identity snapshot, excluding its commit marker.
func latestIdentityBaseHash(path string) (string, error) {
	var pending, latest []json.RawMessage
	committed := false
	err := scanJSONL(path, func(lineNo int, line []byte) error {
		var typ struct {
			RecordType string `json:"record_type"`
		}
		if err := json.Unmarshal(line, &typ); err != nil {
			return fmt.Errorf("identity snapshot %s:%d: %w", path, lineNo, err)
		}
		switch typ.RecordType {
		case "character_identity":
			pending = append(pending, append(json.RawMessage(nil), line...))
		case "character_identities_snapshot":
			latest = pending
			pending = nil
			committed = true
		}
		return nil
	})
	if err != nil || !committed {
		return "", err
	}
	if latest == nil {
		latest = []json.RawMessage{}
	}
	raw, err := json.Marshal(latest)
	if err != nil {
		return "", err
	}
	return reviewlog.Hash(raw)
}

func latestDraftTime(events []reviewlog.Event, target, baseHash string) (time.Time, error) {
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Target == target && e.BaseHash == baseHash && e.Action == "draft" {
			at, err := time.Parse(time.RFC3339Nano, e.Timestamp)
			if err != nil {
				return time.Time{}, fmt.Errorf("review %s timestamp: %w", e.EventID, err)
			}
			return at, nil
		}
	}
	return time.Time{}, nil
}

func summaryFreshAt(summary SummaryRow, editedAt time.Time) time.Time {
	generatedAt, err := time.Parse(time.RFC3339Nano, summary.GeneratedAt)
	if err != nil {
		generatedAt = time.Time{}
	}
	if editedAt.After(generatedAt) {
		return editedAt
	}
	return generatedAt
}

func cardEvidence(rec sceneCardJSONLRecord) []string {
	if len(rec.Claims) == 0 {
		return rec.Evidence
	}
	seen := map[string]bool{}
	var out []string
	for _, claim := range rec.Claims {
		for _, pid := range claim.Evidence {
			if !seen[pid] {
				seen[pid] = true
				out = append(out, pid)
			}
		}
	}
	return out
}

func (s *Store) validateCardEvidence(sceneID, pid string) error {
	scene, err := s.InspectScene(sceneID)
	if err != nil {
		return err
	}
	start, err := s.InspectParagraph(scene.ParagraphStart)
	if err != nil {
		return err
	}
	end, err := s.InspectParagraph(scene.ParagraphEnd)
	if err != nil {
		return err
	}
	paragraph, err := s.InspectParagraph(pid)
	if err != nil {
		return fmt.Errorf("unknown evidence paragraph %q", pid)
	}
	if paragraph.ChapterID != scene.ChapterID || paragraph.Ordinal < start.Ordinal || paragraph.Ordinal > end.Ordinal {
		return fmt.Errorf("evidence paragraph %q is outside scene %s", pid, sceneID)
	}
	return nil
}
