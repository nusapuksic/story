package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/review"
)

// Entity snapshots are derived from scene-card signals. Until that layer has
// been rebuilt after a correction, queries use cards and source paragraphs.
func entityContextNeedsRefresh(p *project.Project, chapterID string) (bool, error) {
	items, err := review.Open(p).List()
	if err != nil {
		return false, err
	}
	latest, err := entitySnapshotTimes(p.Path(filepath.Join(project.ModelDir, "entities.jsonl")))
	if err != nil {
		return false, err
	}
	for _, item := range items {
		if item.Type != "scene_card" || (chapterID != "" && item.ChapterID != chapterID) {
			continue
		}
		if reviewedCardNeedsEntityRefresh(item, latest[item.ChapterID]) {
			return true, nil
		}
	}
	return false, nil
}

func reviewedCardNeedsEntityRefresh(item review.Item, snapshotAt time.Time) bool {
	// A rejected card must not continue contributing its old entity candidates.
	if item.Status == "rejected" || item.Stale {
		return true
	}
	if item.Status != "accepted" && item.Status != "draft" {
		return false
	}
	var before, after struct {
		POV          []string `json:"pov"`
		Participants []string `json:"participants"`
		Entities     []string `json:"entities"`
		Locations    []string `json:"locations"`
	}
	if json.Unmarshal(item.Base, &before) != nil || json.Unmarshal(item.Effective, &after) != nil {
		return true
	}
	if reflect.DeepEqual(before, after) {
		return false
	}
	if snapshotAt.IsZero() {
		return true
	}
	for i := len(item.History) - 1; i >= 0; i-- {
		event := item.History[i]
		if event.Action != "draft" || event.BaseHash != item.BaseHash {
			continue
		}
		changedAt, err := time.Parse(time.RFC3339Nano, event.Timestamp)
		return err != nil || !snapshotAt.After(changedAt)
	}
	return true
}

func entitySnapshotTimes(path string) (map[string]time.Time, error) {
	latest := map[string]time.Time{}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return latest, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for line := 1; scanner.Scan(); line++ {
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		var record struct {
			RecordType  string `json:"record_type"`
			ChapterID   string `json:"chapter_id"`
			CommittedAt string `json:"committed_at"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		if record.RecordType != "entity_snapshot" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, record.CommittedAt)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: invalid committed_at: %w", path, line, err)
		}
		latest[record.ChapterID] = at
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return latest, nil
}
