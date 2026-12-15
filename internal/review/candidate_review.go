package review

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
	"github.com/nusapuksic/story/internal/store"
)

var ErrImmutableCandidate = errors.New("analysis candidate payloads are immutable; submit a new task alternative or use story analysis select to choose another candidate")

func (s *Service) showCandidate(target string) (Item, error) {
	id := strings.TrimPrefix(target, "candidate:")
	if id == "" {
		return Item{}, fmt.Errorf("review target %s: %w", target, store.ErrNotFound)
	}
	records, err := candidate.Load(s.Project.Dir)
	if err != nil {
		return Item{}, err
	}
	for _, record := range records {
		if record.ID != id {
			continue
		}
		events, err := reviewlog.Load(s.journalPath())
		if err != nil {
			return Item{}, err
		}
		item, err := candidateItem(record, events)
		if err != nil {
			return Item{}, err
		}
		if len(record.Citations) == 0 {
			return item, nil
		}
		repo, err := manuscriptrepo.OpenReadOnly(s.Project.Path(project.StoryDBPath))
		if err != nil {
			return Item{}, err
		}
		defer repo.Close()
		for _, citation := range record.Citations {
			ref, err := repo.ResolveParagraphRevision(citation.ParagraphID, citation.ParagraphRevisionID, citation.SourceRevisionID)
			if err != nil {
				return Item{}, fmt.Errorf("review candidate %s historical citation: %w", id, err)
			}
			item.Paragraphs = append(item.Paragraphs, Paragraph{ID: ref.ParagraphID, ParagraphRevisionID: ref.ParagraphRevisionID, SourceRevisionID: ref.SourceRevisionID, ChapterID: ref.ChapterID, Text: ref.Text})
		}
		return item, nil
	}
	return Item{}, fmt.Errorf("review target %s: %w", target, store.ErrNotFound)
}

func (s *Service) listCandidates(events []reviewlog.Event) ([]Item, error) {
	records, err := candidate.Load(s.Project.Dir)
	if err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(records))
	for _, record := range records {
		item, err := candidateItem(record, events)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func candidateItem(record candidate.Record, events []reviewlog.Event) (Item, error) {
	item, err := makeItem("candidate:"+record.ID, record.Payload, nil, events)
	if err != nil {
		return Item{}, err
	}
	if record.PayloadHash != "sha256:"+item.BaseHash {
		return Item{}, fmt.Errorf("review candidate %s: payload hash does not match immutable base", record.ID)
	}
	item.Type = "analysis_candidate"
	item.ChapterID = record.ChapterID
	// Every alternative remains reviewable. Selection changes the effective
	// proposal without moving this exact candidate's review history.
	item.Inactive = false
	return item, nil
}
