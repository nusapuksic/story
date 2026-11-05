package analysis

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
)

// inputSnapshot holds durable metadata and the current TOC, but reads chapter
// files lazily. An unavailable unrelated chapter cannot stale local work.
type inputSnapshot struct {
	ChapterIDs   []string
	project      *project.Project
	chapters     map[string]*manuscript.Chapter
	entries      map[string][]manuscript.TOCEntry
	toc          manuscript.TOC
	refs         map[string][]manuscriptrepo.ParagraphReference
	sceneMarkers []string
}

func readInputs(p *project.Project, repo *manuscriptrepo.Repository) (*inputSnapshot, error) {
	chapters, err := repo.CurrentChapters()
	if err != nil {
		return nil, err
	}
	evidenceChapters, refs, err := repo.EvidenceSnapshot()
	if err != nil {
		return nil, err
	}
	s := &inputSnapshot{ChapterIDs: []string{}, project: p, chapters: map[string]*manuscript.Chapter{}, entries: map[string][]manuscript.TOCEntry{}, refs: map[string][]manuscriptrepo.ParagraphReference{}, sceneMarkers: append([]string{}, p.Config.Manuscript.SceneBreakMarkers...)}
	for _, ch := range chapters {
		if _, exists := s.chapters[ch.ID]; exists {
			return nil, fmt.Errorf("%w: duplicate durable chapter %q", ErrStaleInputs, ch.ID)
		}
		s.ChapterIDs = append(s.ChapterIDs, ch.ID)
		s.chapters[ch.ID] = ch
	}
	for _, ref := range refs {
		s.refs[ref.ChapterID] = append(s.refs[ref.ChapterID], ref)
	}
	// Read-only plans need not hold a project mutation lock. Detect a sync
	// between the two durable reads rather than combine old blocks with new
	// paragraph revisions in one supposedly synchronized evidence window.
	if len(evidenceChapters) != len(chapters) {
		return nil, fmt.Errorf("%w: durable chapter snapshot changed during input collection", ErrStaleInputs)
	}
	for i, ch := range chapters {
		header := evidenceChapters[i]
		if header.ID != ch.ID || header.Order != ch.Order || header.Title != ch.Title || header.File != ch.File {
			return nil, fmt.Errorf("%w: durable chapter snapshot changed during input collection", ErrStaleInputs)
		}
		paragraphs := s.refs[ch.ID]
		index := 0
		for _, block := range ch.Blocks {
			if !block.Type.Citable() {
				continue
			}
			if index >= len(paragraphs) || paragraphs[index].ParagraphID != block.ParagraphID || paragraphs[index].Text != block.Text || paragraphs[index].BlockType != string(block.Type) {
				return nil, fmt.Errorf("%w: durable paragraph snapshot changed during input collection", ErrStaleInputs)
			}
			index++
		}
		if index != len(paragraphs) {
			return nil, fmt.Errorf("%w: durable paragraph snapshot changed during input collection", ErrStaleInputs)
		}
	}
	data, err := readProjectFile(p.Dir, project.TOCPath)
	if errors.Is(err, os.ErrNotExist) && len(chapters) == 0 {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read manuscript TOC: %v", ErrStaleInputs, err)
	}
	if _, err := toml.Decode(string(data), &s.toc); err != nil {
		return nil, fmt.Errorf("%w: parse manuscript TOC: %v", ErrStaleInputs, err)
	}
	if s.toc.Version != 1 {
		return nil, fmt.Errorf("%w: unsupported manuscript TOC version %d", ErrStaleInputs, s.toc.Version)
	}
	for _, entry := range s.toc.Chapters {
		s.entries[entry.ID] = append(s.entries[entry.ID], entry)
	}
	return s, nil
}

// workInputs returns a signature of precisely the selected prose and metadata.
// Source occurrence IDs are deliberately excluded from signatures: a sync of
// another chapter creates new occurrences even for unchanged paragraphs.
// Issued evidence still carries exact occurrence IDs for historical resolution.
func (s *inputSnapshot) workInputs(work Work) (string, []Citation, bool, error) {
	if work.ChapterID != "" {
		return s.chapterInputs(work.ChapterID)
	}
	if work.Kind != "book-summary" {
		return "", nil, false, fmt.Errorf("%w: task %s requires an explicit chapter scope", ErrStaleInputs, work.Kind)
	}
	type bookInputs struct {
		Version  string
		TOC      manuscript.TOC
		Chapters []string
	}
	input := bookInputs{Version: "story-book-input-v1", TOC: s.toc, Chapters: []string{}}
	evidence := []Citation{}
	synchronized := len(s.toc.Chapters) == len(s.ChapterIDs)
	for i, id := range s.ChapterIDs {
		if len(s.entries[id]) == 0 {
			input.Chapters = append(input.Chapters, "missing-chapter:"+id)
			synchronized = false
			continue
		}
		sig, refs, synced, err := s.chapterInputs(id)
		if err != nil {
			return "", nil, false, err
		}
		input.Chapters = append(input.Chapters, sig)
		evidence = append(evidence, refs...)
		synchronized = synchronized && synced
		if i >= len(s.toc.Chapters) || s.toc.Chapters[i].ID != id {
			synchronized = false
		}
	}
	for id, entries := range s.entries {
		if len(entries) != 1 {
			return "", nil, false, fmt.Errorf("%w: duplicate manuscript TOC chapter %q", ErrStaleInputs, id)
		}
		if _, exists := s.chapters[id]; !exists {
			synchronized = false
		}
	}
	sig, err := inputHash(input)
	return sig, evidence, synchronized, err
}

func (s *inputSnapshot) chapterInputs(id string) (string, []Citation, bool, error) {
	chapter, ok := s.chapters[id]
	if !ok {
		return "", nil, false, fmt.Errorf("%w: chapter %q is not in the synchronized manuscript", ErrStaleInputs, id)
	}
	entries := s.entries[id]
	if len(entries) != 1 {
		return "", nil, false, fmt.Errorf("%w: chapter %q must appear exactly once in the manuscript TOC", ErrStaleInputs, id)
	}
	entry := entries[0]
	rel, err := safeRelativeInputPath(entry.File)
	if err != nil {
		return "", nil, false, fmt.Errorf("%w: chapter %q has an unsafe file path: %v", ErrStaleInputs, id, err)
	}
	raw, err := readProjectFile(s.project.Dir, path.Join(project.ManuscriptDir, rel))
	if err != nil {
		return "", nil, false, fmt.Errorf("%w: read chapter %q: %v", ErrStaleInputs, id, err)
	}
	type revision struct{ ParagraphID, RevisionID string }
	type chapterInput struct {
		Version      string
		TOC          manuscript.TOCEntry
		Bytes        []byte
		SceneMarkers []string
		Revisions    []revision
	}
	input := chapterInput{Version: "story-chapter-input-v1", TOC: entry, Bytes: raw, SceneMarkers: s.sceneMarkers, Revisions: []revision{}}
	evidence := make([]Citation, 0, len(s.refs[id]))
	for _, ref := range s.refs[id] {
		input.Revisions = append(input.Revisions, revision{ParagraphID: ref.ParagraphID, RevisionID: ref.ParagraphRevisionID})
		evidence = append(evidence, Citation{ParagraphID: ref.ParagraphID, ParagraphRevisionID: ref.ParagraphRevisionID, SourceRevisionID: ref.SourceRevisionID})
	}
	// Use the same block parser as explicit synchronization. ParseSource's
	// importer rules intentionally differ for headings adjacent to prose.
	parseEntry := entry
	parseEntry.File = rel
	parsed, err := manuscript.LoadChapter(s.project.Path(project.ManuscriptDir), parseEntry, s.sceneMarkers)
	if err != nil {
		return "", nil, false, fmt.Errorf("%w: parse chapter %q: %v", ErrStaleInputs, id, err)
	}
	checkRaw, err := readProjectFile(s.project.Dir, path.Join(project.ManuscriptDir, rel))
	if err != nil || !bytes.Equal(raw, checkRaw) {
		return "", nil, false, fmt.Errorf("%w: chapter %q changed during input collection", ErrStaleInputs, id)
	}
	title, _ := manuscript.ParseSource(string(raw), s.sceneMarkers)
	blocks := parsed.Blocks
	synchronized := entry.ID == chapter.ID && entry.Order == chapter.Order && entry.Title == chapter.Title && entry.File == chapter.File && entry.SourceKey == chapter.SourceKey && (title == "" || title == chapter.Title) && len(blocks) == len(chapter.Blocks)
	if _, markers := manuscript.StripLegacyParagraphMarkers(raw); markers != 0 {
		synchronized = false
	}
	if synchronized {
		for i, block := range blocks {
			if block.Type != chapter.Blocks[i].Type || block.Text != chapter.Blocks[i].Text {
				synchronized = false
				break
			}
		}
	}
	sig, err := inputHash(input)
	return sig, evidence, synchronized, err
}

func inputHash(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(hash[:]), nil
}

// Normalize separators before validation so Windows drive/UNC/traversal paths
// are unsafe even when a portable project is inspected on another platform.
func safeRelativeInputPath(rel string) (string, error) {
	rel = strings.ReplaceAll(rel, "\\", "/")
	if rel == "" || strings.Contains(rel, ":") || path.IsAbs(rel) || filepath.IsAbs(rel) {
		return "", errors.New("expected a relative project path")
	}
	clean := path.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("path escapes its allowed directory")
	}
	return clean, nil
}

func readProjectFile(projectDir, rel string) ([]byte, error) {
	clean, err := safeRelativeInputPath(rel)
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(projectDir)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("project root must be a directory without a symbolic link")
	}
	current := root
	parts := strings.Split(clean, "/")
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, err = os.Lstat(current)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("symbolic link in project input path %q", rel)
		}
		if i < len(parts)-1 && !info.IsDir() {
			return nil, fmt.Errorf("non-directory component in input path %q", rel)
		}
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("input path %q is not a regular file", rel)
	}
	return os.ReadFile(current)
}
