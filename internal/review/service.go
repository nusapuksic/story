// Package review owns author corrections and decisions on compiled story records.
package review

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/legacyanalysis"
	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
	"github.com/nusapuksic/story/internal/store"
)

var ErrConflict = errors.New("review base or revision changed; refresh the record")

type Paragraph struct {
	ID                  string `json:"id"`
	ChapterID           string `json:"chapter_id"`
	Text                string `json:"text"`
	ParagraphRevisionID string `json:"paragraph_revision_id,omitempty"`
	SourceRevisionID    string `json:"source_revision_id,omitempty"`
}

type Item struct {
	Target     string            `json:"target"`
	Type       string            `json:"type"`
	ChapterID  string            `json:"chapter_id,omitempty"`
	BaseHash   string            `json:"base_hash"`
	Revision   string            `json:"revision,omitempty"`
	Status     string            `json:"status"`
	Stale      bool              `json:"stale"`
	Inactive   bool              `json:"inactive,omitempty"`
	Base       json.RawMessage   `json:"base"`
	Effective  json.RawMessage   `json:"effective"`
	Paragraphs []Paragraph       `json:"paragraphs,omitempty"`
	History    []reviewlog.Event `json:"history,omitempty"`
}

type Service struct{ Project *project.Project }

func Open(p *project.Project) *Service { return &Service{Project: p} }

func (s *Service) journalPath() string {
	return s.Project.Path(filepath.Join(project.ReviewsDir, "decisions.jsonl"))
}

func (s *Service) List() ([]Item, error) {
	if err := project.ValidatePaths(s.Project.Dir); err != nil {
		return nil, err
	}
	bases, context, err := s.loadBases("")
	if err != nil {
		return nil, err
	}
	events, err := reviewlog.Load(s.journalPath())
	if err != nil {
		return nil, err
	}
	targets := make([]string, 0, len(bases))
	for target := range bases {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	st, err := store.OpenReadOnly(s.Project.Path(project.IndexPath))
	if err != nil {
		return nil, err
	}
	scenes, err := st.AllScenes()
	st.Close()
	if err != nil {
		return nil, err
	}
	chapterByScene := map[string]string{}
	for _, scene := range scenes {
		chapterByScene[scene.ID] = scene.ChapterID
	}
	items := make([]Item, 0, len(targets))
	for _, target := range targets {
		item, err := makeItem(target, bases[target], context[target], events)
		if err != nil {
			return nil, err
		}
		if item.Type == "scene_card" {
			item.ChapterID = chapterByScene[strings.TrimPrefix(target, "scene_card:")]
		}
		if item.Type == "chapter_summary" {
			item.ChapterID = strings.TrimPrefix(target, "chapter_summary:")
		}
		items = append(items, item)
	}
	candidates, err := s.listCandidates(events)
	if err != nil {
		return nil, err
	}
	return append(items, candidates...), nil
}

func (s *Service) Show(target string) (Item, error) {
	if err := project.ValidatePaths(s.Project.Dir); err != nil {
		return Item{}, err
	}
	if strings.HasPrefix(target, "candidate:") {
		return s.showCandidate(target)
	}
	bases, context, err := s.loadBases(target)
	if err != nil {
		return Item{}, err
	}
	base, ok := bases[target]
	active := ok
	if !ok {
		if strings.HasPrefix(target, "scene_card:") {
			cards, err := latestJSONL(s.Project.Path(filepath.Join(project.ModelDir, "scenes.jsonl")), func(typ string, raw json.RawMessage) string {
				if typ != "scene_card" {
					return ""
				}
				var key struct {
					SceneID string `json:"scene_id"`
				}
				if json.Unmarshal(raw, &key) != nil {
					return ""
				}
				return "scene_card:" + key.SceneID
			})
			if err != nil {
				return Item{}, err
			}
			base, ok = cards[target]
			if ok {
				context[target] = nil
			}
		}
		if !ok {
			return Item{}, fmt.Errorf("review target %s: %w", target, store.ErrNotFound)
		}
	}
	events, err := reviewlog.Load(s.journalPath())
	if err != nil {
		return Item{}, err
	}
	item, err := makeItem(target, base, context[target], events)
	if len(item.Paragraphs) > 0 {
		item.ChapterID = item.Paragraphs[0].ChapterID
	}
	if item.Type == "chapter_summary" {
		item.ChapterID = strings.TrimPrefix(target, "chapter_summary:")
	}
	item.Inactive = !active
	return item, err
}

func makeItem(target string, base json.RawMessage, paragraphs []Paragraph, events []reviewlog.Event) (Item, error) {
	hash, err := reviewlog.Hash(base)
	if err != nil {
		return Item{}, err
	}
	state, err := reviewlog.Resolve(events, target, hash)
	if err != nil {
		return Item{}, err
	}
	item := Item{Target: target, Type: targetType(target), BaseHash: hash, Revision: state.Revision, Status: state.Status, Stale: state.Stale, Base: append(json.RawMessage(nil), base...), Effective: append(json.RawMessage(nil), base...), Paragraphs: paragraphs}
	if len(state.Replacement) > 0 {
		item.Effective = append(json.RawMessage(nil), state.Replacement...)
	}
	for _, event := range events {
		if event.Target == target {
			item.History = append(item.History, event)
		}
	}
	return item, nil
}

func targetType(target string) string {
	if strings.HasPrefix(target, "candidate:") {
		return "analysis_candidate"
	}
	if strings.HasPrefix(target, "scene_card:") {
		return "scene_card"
	}
	if strings.HasPrefix(target, "chapter_summary:") {
		return "chapter_summary"
	}
	return target
}

func (s *Service) Save(target string, replacement json.RawMessage, expectedBaseHash, expectedRevision, note string) (Item, error) {
	return s.write(target, "draft", replacement, expectedBaseHash, expectedRevision, note, "")
}

func (s *Service) Decide(target, action, expectedBaseHash, expectedRevision, note string) (Item, error) {
	if action != "accept" && action != "reject" && action != "note" && action != "undo" {
		return Item{}, fmt.Errorf("invalid review action %q", action)
	}
	return s.write(target, action, nil, expectedBaseHash, expectedRevision, note, "")
}

// Supersede marks an old target as replaced by another operational target.
// It never grants acceptance to the new target.
func (s *Service) Supersede(oldTarget, newTarget, expectedBaseHash, expectedRevision, note string) (Item, error) {
	return s.write(oldTarget, "supersede", nil, expectedBaseHash, expectedRevision, note, newTarget)
}

func (s *Service) write(target, action string, replacement json.RawMessage, expectedBaseHash, expectedRevision, note, newTarget string) (Item, error) {
	if strings.HasPrefix(target, "candidate:") && (action == "draft" || action == "supersede") {
		return Item{}, ErrImmutableCandidate
	}
	release, err := reviewlog.LockProject(s.Project.Dir)
	if err != nil {
		return Item{}, err
	}
	defer release()
	item, err := s.Show(target)
	if err != nil {
		return Item{}, err
	}
	if item.BaseHash != expectedBaseHash || item.Revision != expectedRevision || (item.Stale && action != "undo") {
		return Item{}, ErrConflict
	}
	if item.Inactive && action != "supersede" {
		return Item{}, errors.New("historical target can only be superseded")
	}
	if action == "supersede" {
		newItem, err := s.Show(newTarget)
		if err != nil {
			return Item{}, fmt.Errorf("new target: %w", err)
		}
		if newItem.Inactive {
			return Item{}, errors.New("new supersede target is not current")
		}
	}
	if action == "draft" {
		replacement, err = s.validateReplacement(item, replacement)
		if err != nil {
			return Item{}, err
		}
	}
	event := reviewlog.Event{Version: reviewlog.Version, EventID: "rev-" + ids.NewULID(), Target: target, BaseHash: item.BaseHash, ParentRevision: item.Revision, Action: action, Replacement: replacement, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Note: note, NewTarget: newTarget}
	if item.Type == "analysis_candidate" {
		event.CandidateID = strings.TrimPrefix(target, "candidate:")
	}
	if err := reviewlog.Validate(event); err != nil {
		return Item{}, err
	}
	if err := appendEvent(s.journalPath(), event); err != nil {
		return Item{}, err
	}
	if item.Type != "analysis_candidate" {
		if err := store.Rebuild(s.Project); err != nil {
			return Item{}, fmt.Errorf("review event %s was saved but index refresh failed; run story index rebuild: %w", event.EventID, err)
		}
	}
	return s.Show(target)
}

func appendEvent(path string, event reviewlog.Event) error {
	if err := pathpolicy.CheckPath(path); err != nil {
		return err
	}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(append(data, '\n'))
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	return errors.Join(writeErr, closeErr)
}

func (s *Service) loadBases(contextTarget string) (map[string]json.RawMessage, map[string][]Paragraph, error) {
	st, err := store.OpenReadOnly(s.Project.Path(project.IndexPath))
	if err != nil {
		return nil, nil, err
	}
	defer st.Close()
	scenes, err := st.AllScenes()
	if err != nil {
		return nil, nil, err
	}
	active := make(map[string]store.SceneRow, len(scenes))
	for _, scene := range scenes {
		active[scene.ID] = scene
	}
	bases := map[string]json.RawMessage{}
	context := map[string][]Paragraph{}
	sceneCards, err := latestJSONL(s.Project.Path(filepath.Join(project.ModelDir, "scenes.jsonl")), func(typ string, raw json.RawMessage) string {
		if typ != "scene_card" {
			return ""
		}
		var key struct {
			SceneID string `json:"scene_id"`
		}
		if json.Unmarshal(raw, &key) != nil {
			return ""
		}
		return "scene_card:" + key.SceneID
	})
	if err != nil {
		return nil, nil, err
	}
	for target, raw := range sceneCards {
		id := strings.TrimPrefix(target, "scene_card:")
		scene, ok := active[id]
		if !ok {
			continue
		}
		var card struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(raw, &card) != nil || card.Status == "skipped" {
			continue
		}
		bases[target] = raw
		if target != contextTarget {
			continue
		}
		paragraphs, err := st.ParagraphsByChapter(scene.ChapterID)
		if err != nil {
			return nil, nil, err
		}
		start, end := -1, -1
		for i, p := range paragraphs {
			if p.ID == scene.ParagraphStart {
				start = i
			}
			if p.ID == scene.ParagraphEnd {
				end = i
			}
		}
		if start < 0 || end < start {
			return nil, nil, fmt.Errorf("scene %s has invalid paragraph range", id)
		}
		for _, p := range paragraphs[start : end+1] {
			context[target] = append(context[target], Paragraph{ID: p.ID, ChapterID: p.ChapterID, Text: p.Text})
		}
	}
	summaries, err := latestJSONL(s.Project.Path(filepath.Join(project.ModelDir, "summaries.jsonl")), func(typ string, raw json.RawMessage) string {
		if typ == "book_summary" {
			return "book_summary"
		}
		if typ != "chapter_summary" {
			return ""
		}
		var key struct {
			ChapterID string `json:"chapter_id"`
		}
		if json.Unmarshal(raw, &key) != nil {
			return ""
		}
		return "chapter_summary:" + key.ChapterID
	})
	if err != nil {
		return nil, nil, err
	}
	for target, raw := range summaries {
		bases[target] = raw
		if target == contextTarget && strings.HasPrefix(target, "chapter_summary:") {
			paragraphs, err := st.ParagraphsByChapter(strings.TrimPrefix(target, "chapter_summary:"))
			if err != nil {
				return nil, nil, err
			}
			for _, p := range paragraphs {
				context[target] = append(context[target], Paragraph{ID: p.ID, ChapterID: p.ChapterID, Text: p.Text})
			}
		}
	}
	identities, snap, err := legacyanalysis.ReadLatestCharacterIdentities(s.Project.Path(filepath.Join(project.ModelDir, "character_identities.jsonl")))
	if err != nil {
		return nil, nil, err
	}
	if snap != nil {
		raw, err := json.Marshal(identities)
		if err != nil {
			return nil, nil, err
		}
		bases["character_identities"] = raw
	}
	return bases, context, nil
}

func latestJSONL(path string, key func(string, json.RawMessage) string) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for line := 1; s.Scan(); line++ {
		raw := bytes.TrimSpace(s.Bytes())
		if len(raw) == 0 {
			continue
		}
		var typ struct {
			RecordType string `json:"record_type"`
		}
		if err := json.Unmarshal(raw, &typ); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		if target := key(typ.RecordType, raw); target != "" {
			out[target] = append(json.RawMessage(nil), raw...)
		}
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}
