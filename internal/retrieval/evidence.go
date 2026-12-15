package retrieval

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscript"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
)

const DefaultEvidenceBytes = 96 * 1024
const MaxEvidenceBytes = 16 * 1024 * 1024

var ErrStaleCursor = errors.New("stale_cursor: evidence state changed; restart retrieval without a cursor")
var ErrInvalidCursor = errors.New("invalid_cursor: cursor does not match this evidence request")
var ErrChapterNotFound = errors.New("unknown chapter")

type EvidenceOptions struct {
	ChapterID, Basis, Cursor string
	MaxRecords, MaxBytes     int
	// ManuscriptOnly excludes generated records and unrelated journal state from
	// both the results and the cursor identity.
	ManuscriptOnly bool
	// CandidateFreshness belongs to the application layer. Retrieval never
	// infers freshness merely from publication or author review status.
	CandidateFreshness func(candidate.Record) (string, error)
}

type ManuscriptEvidence struct {
	manuscriptrepo.ParagraphReference
	Origin    string `json:"origin"`
	Freshness string `json:"freshness"`
	Trust     string `json:"trust"`
}

type AuthorEvidence struct {
	authorcontext.Entry
	Origin    string `json:"origin"`
	Freshness string `json:"freshness"`
	Trust     string `json:"trust"`
}

// AnalysisEvidence distinguishes selected generated candidates from legacy
// unbound interpretations. Neither collection becomes manuscript authority.
type AnalysisEvidence struct {
	ID                 string          `json:"id"`
	Kind               string          `json:"kind"`
	ChapterID          string          `json:"chapter_id,omitempty"`
	Origin             string          `json:"origin"`
	Freshness          string          `json:"freshness"`
	Trust              string          `json:"trust"`
	Payload            json.RawMessage `json:"payload"`
	CandidateID        string          `json:"candidate_id,omitempty"`
	LogicalKey         string          `json:"logical_key,omitempty"`
	ReviewStatus       string          `json:"review_status,omitempty"`
	ReviewRevision     string          `json:"review_revision,omitempty"`
	ReviewReplacement  json.RawMessage `json:"review_replacement,omitempty"`
	SourceSignature    string          `json:"source_signature,omitempty"`
	ContextSignature   string          `json:"context_signature,omitempty"`
	SelectionSignature string          `json:"selection_signature,omitempty"`
	ContractVersion    string          `json:"contract_version,omitempty"`
	InstructionVersion string          `json:"instruction_version,omitempty"`
}

type EvidenceCounts struct {
	ManuscriptEvidence int `json:"manuscript_evidence"`
	AuthorContext      int `json:"author_context"`
	Analysis           int `json:"analysis"`
}

type EvidenceLimits struct {
	MaxRecords       int    `json:"max_records"`
	MaxBytes         int    `json:"max_bytes"`
	ReturnedRecords  int    `json:"returned_records"`
	ReturnedBytes    int    `json:"returned_bytes"`
	ByteAccounting   string `json:"byte_accounting"`
	Truncated        bool   `json:"truncated"`
	TruncationReason string `json:"truncation_reason,omitempty"`
}

type MissingAnalysis struct {
	Kind      string `json:"kind"`
	ChapterID string `json:"chapter_id,omitempty"`
	Reason    string `json:"reason"`
}

type EvidenceResponse struct {
	Version                string               `json:"version"`
	ProjectID              string               `json:"project_id"`
	Query                  string               `json:"query"`
	Basis                  string               `json:"basis"`
	SearchMethod           string               `json:"search_method"`
	SourceSignature        string               `json:"source_signature"`
	ContextSignature       string               `json:"context_signature"`
	SelectionSignature     string               `json:"selection_signature"`
	AuthorContextScope     string               `json:"author_context_scope,omitempty"`
	RequestedChapterScope  []string             `json:"requested_chapter_scope"`
	SearchedChapterScope   []string             `json:"searched_chapter_scope"`
	ManuscriptEvidence     []ManuscriptEvidence `json:"manuscript_evidence"`
	AuthorContext          []AuthorEvidence     `json:"author_context"`
	Analysis               []AnalysisEvidence   `json:"analysis"`
	ReturnedCounts         EvidenceCounts       `json:"returned_counts"`
	Limits                 EvidenceLimits       `json:"limits"`
	NextCursor             string               `json:"next_cursor,omitempty"`
	UnsynchronizedMarkdown bool                 `json:"unsynchronized_markdown"`
	Warnings               []string             `json:"warnings"`
	MissingAnalysis        []MissingAnalysis    `json:"missing_analysis"`
	Coverage               string               `json:"coverage"`
	TotalRecords           int                  `json:"-"`
}

type evidenceCursor struct {
	Version   int    `json:"v"`
	Request   string `json:"request"`
	Source    string `json:"source"`
	Context   string `json:"context"`
	Selection string `json:"selection"`
	Offset    int    `json:"offset"`
}

// Retrieve searches the synchronized durable snapshot and canonical journals.
// It uses case-insensitive AND substring matching; '*' requests all records.
// Limits apply to the UTF-8 JSON bytes of returned records, excluding envelope
// metadata. No index rebuild, manuscript sync, inference, or write is performed.
func Retrieve(p *project.Project, query string, opts EvidenceOptions) (EvidenceResponse, error) {
	if err := project.ValidatePaths(p.Dir); err != nil {
		return EvidenceResponse{}, err
	}
	if opts.Basis == "" {
		opts.Basis = "manuscript"
	}
	if opts.Basis != "manuscript" && opts.Basis != "author-context" && opts.Basis != "both" {
		return EvidenceResponse{}, errors.New("basis must be manuscript, author-context, or both")
	}
	if opts.ManuscriptOnly && opts.Basis != "manuscript" {
		return EvidenceResponse{}, errors.New("manuscript-only evidence requires manuscript basis")
	}
	if strings.TrimSpace(query) == "" {
		return EvidenceResponse{}, errors.New("evidence query must not be empty; use '*' for all records")
	}
	if opts.MaxRecords == 0 {
		opts.MaxRecords = 20
	}
	if opts.MaxRecords < 1 || opts.MaxRecords > 1000 {
		return EvidenceResponse{}, errors.New("max evidence records must be between 1 and 1000")
	}
	if opts.MaxBytes == 0 {
		opts.MaxBytes = p.Config.Task.EvidenceLimitBytes
		if opts.MaxBytes == 0 {
			opts.MaxBytes = DefaultEvidenceBytes
		}
	}
	if opts.MaxBytes < 1 || opts.MaxBytes > MaxEvidenceBytes {
		return EvidenceResponse{}, fmt.Errorf("evidence byte limit must be between 1 and %d", MaxEvidenceBytes)
	}
	repo, err := manuscriptrepo.OpenReadOnly(p.Path(project.StoryDBPath))
	if err != nil {
		return EvidenceResponse{}, err
	}
	defer repo.Close()
	chapters, refs, err := repo.EvidenceSnapshot()
	if err != nil {
		return EvidenceResponse{}, err
	}
	source, err := signatureForSnapshot(p, chapters, refs)
	if err != nil {
		return EvidenceResponse{}, err
	}
	contextSignature, selection, err := journalSignatures(p, opts.ManuscriptOnly)
	if err != nil {
		return EvidenceResponse{}, err
	}
	result := EvidenceResponse{Version: "story-evidence-v1", ProjectID: p.Config.ProjectID, Query: query, Basis: opts.Basis, SearchMethod: "case_insensitive_all_terms_substring", SourceSignature: source, ContextSignature: contextSignature, SelectionSignature: selection, RequestedChapterScope: []string{}, SearchedChapterScope: []string{}, ManuscriptEvidence: []ManuscriptEvidence{}, AuthorContext: []AuthorEvidence{}, Analysis: []AnalysisEvidence{}, Warnings: []string{}, MissingAnalysis: []MissingAnalysis{}, Coverage: "query_matches_only; empty results never establish manuscript absence", Limits: EvidenceLimits{MaxRecords: opts.MaxRecords, MaxBytes: opts.MaxBytes, ByteAccounting: "sum_of_utf8_json_record_bytes_excluding_envelope"}}
	if opts.ChapterID != "" {
		result.RequestedChapterScope = []string{opts.ChapterID}
	}
	for _, ch := range chapters {
		if opts.ChapterID == "" || opts.ChapterID == ch.ID {
			result.SearchedChapterScope = append(result.SearchedChapterScope, ch.ID)
		}
	}
	if opts.ChapterID != "" && len(result.SearchedChapterScope) == 0 {
		return EvidenceResponse{}, fmt.Errorf("%w %q", ErrChapterNotFound, opts.ChapterID)
	}
	if opts.Basis != "manuscript" {
		result.AuthorContextScope = "project"
	}
	if opts.Basis == "author-context" {
		result.SearchedChapterScope = []string{}
	}
	if opts.Basis != "manuscript" && opts.ChapterID != "" {
		result.Warnings = append(result.Warnings, "Author context is project-wide; the chapter restriction applies only to manuscript and analysis records.")
	}
	current, err := repo.CurrentChapters()
	if err != nil {
		return EvidenceResponse{}, err
	}
	result.UnsynchronizedMarkdown, err = unsynchronized(p, current)
	if err != nil {
		result.UnsynchronizedMarkdown = true
		result.Warnings = append(result.Warnings, "Markdown cannot be fully read: "+err.Error())
	}
	if result.UnsynchronizedMarkdown {
		result.Warnings = append(result.Warnings, "Evidence is the last synchronized snapshot; run story sync to reconcile Markdown.")
	}
	request := evidenceHash(p.Config.ProjectID, query, opts.Basis, opts.ChapterID, fmt.Sprint(opts.CandidateFreshness != nil))
	if opts.ManuscriptOnly {
		request = evidenceHash(request, "manuscript_only")
	}
	cursor := evidenceCursor{Version: 1, Request: request, Source: source, Context: contextSignature, Selection: selection}
	if opts.Cursor != "" {
		if len(opts.Cursor) > 8192 {
			return EvidenceResponse{}, ErrInvalidCursor
		}
		data, e := base64.RawURLEncoding.DecodeString(opts.Cursor)
		if e != nil || json.Unmarshal(data, &cursor) != nil || cursor.Version != 1 || cursor.Request != request || cursor.Offset < 0 {
			return EvidenceResponse{}, ErrInvalidCursor
		}
		if cursor.Source != source || cursor.Context != contextSignature || cursor.Selection != selection {
			return EvidenceResponse{}, ErrStaleCursor
		}
	}
	type record struct {
		collection string
		value      any
	}
	records := []record{}
	if opts.Basis != "author-context" {
		freshness := "synchronized"
		if result.UnsynchronizedMarkdown {
			freshness = "stale_to_markdown"
		}
		for _, ref := range refs {
			if (opts.ChapterID == "" || ref.ChapterID == opts.ChapterID) && matches(query, ref.Text) {
				records = append(records, record{"manuscript", ManuscriptEvidence{ParagraphReference: ref, Origin: "manuscript", Freshness: freshness, Trust: "source_evidence"}})
			}
		}
	}
	if opts.Basis != "manuscript" {
		entries, e := authorcontext.List(p.Dir)
		if e != nil {
			return EvidenceResponse{}, e
		}
		for _, entry := range entries {
			if entry.Status != "retired" && matches(query, entry.Text) {
				records = append(records, record{"author", AuthorEvidence{Entry: entry, Origin: "author_context", Freshness: "current_revision", Trust: "author_declaration"}})
			}
		}
	}
	if opts.Basis != "author-context" && !opts.ManuscriptOnly {
		analyses, availability, err := analysisEvidence(p, opts)
		if err != nil {
			return EvidenceResponse{}, err
		}
		for _, a := range analyses {
			if matches(query, string(a.Payload)) {
				records = append(records, record{"analysis", a})
			}
		}
		result.MissingAnalysis = missingInventory(result.SearchedChapterScope, opts.ChapterID == "", availability)
	}
	result.TotalRecords = len(records)
	if cursor.Offset > len(records) {
		return EvidenceResponse{}, ErrInvalidCursor
	}
	next := cursor.Offset
	for ; next < len(records); next++ {
		r := records[next]
		encoded, e := json.Marshal(r.value)
		if e != nil {
			return EvidenceResponse{}, e
		}
		if result.Limits.ReturnedRecords == opts.MaxRecords {
			result.Limits.TruncationReason = "record_limit"
			break
		}
		if result.Limits.ReturnedBytes+len(encoded) > opts.MaxBytes {
			result.Limits.TruncationReason = "byte_limit"
			if result.Limits.ReturnedRecords == 0 {
				result.Limits.TruncationReason = "oversized_record"
			}
			break
		}
		switch r.collection {
		case "manuscript":
			result.ManuscriptEvidence = append(result.ManuscriptEvidence, r.value.(ManuscriptEvidence))
			result.ReturnedCounts.ManuscriptEvidence++
		case "author":
			result.AuthorContext = append(result.AuthorContext, r.value.(AuthorEvidence))
			result.ReturnedCounts.AuthorContext++
		case "analysis":
			result.Analysis = append(result.Analysis, r.value.(AnalysisEvidence))
			result.ReturnedCounts.Analysis++
		}
		result.Limits.ReturnedRecords++
		result.Limits.ReturnedBytes += len(encoded)
	}
	if next < len(records) {
		result.Limits.Truncated = true
		cursor.Offset = next
		data, _ := json.Marshal(cursor)
		result.NextCursor = base64.RawURLEncoding.EncodeToString(data)
	}
	// Journals and Markdown are independent files. Recheck every authority
	// after collecting records so a concurrent edit cannot label newer text
	// with an older signature (or issue a cursor for mixed input snapshots).
	finalChapters, finalRefs, err := repo.EvidenceSnapshot()
	if err != nil {
		return EvidenceResponse{}, err
	}
	finalSource, err := signatureForSnapshot(p, finalChapters, finalRefs)
	if err != nil {
		return EvidenceResponse{}, err
	}
	finalContext, finalSelection, err := journalSignatures(p, opts.ManuscriptOnly)
	if err != nil {
		return EvidenceResponse{}, err
	}
	if finalSource != source || finalContext != contextSignature || finalSelection != selection {
		return EvidenceResponse{}, ErrStaleCursor
	}
	return result, nil
}

func journalSignatures(p *project.Project, manuscriptOnly bool) (string, string, error) {
	if manuscriptOnly {
		return "", "", nil
	}
	context, err := authorcontext.Signature(p.Dir)
	if err != nil {
		return "", "", err
	}
	selection, err := treeSignature(p, []string{project.ModelDir, project.ReviewsDir})
	return context, selection, err
}

func matches(query, text string) bool {
	if strings.TrimSpace(query) == "*" {
		return true
	}
	text = strings.ToLower(text)
	for _, term := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

// SourceSignature pins both author-controlled manuscript bytes and synchronized
// revision references. Relative paths preserve it across project relocation.
// It is the same signature returned by Retrieve for task/evidence comparisons.
func SourceSignature(p *project.Project) (string, error) {
	if err := project.ValidatePaths(p.Dir); err != nil {
		return "", err
	}
	repo, err := manuscriptrepo.OpenReadOnly(p.Path(project.StoryDBPath))
	if err != nil {
		return "", err
	}
	defer repo.Close()
	chapters, refs, err := repo.EvidenceSnapshot()
	if err != nil {
		return "", err
	}
	return signatureForSnapshot(p, chapters, refs)
}

func signatureForSnapshot(p *project.Project, chapters []manuscriptrepo.EvidenceChapter, refs []manuscriptrepo.ParagraphReference) (string, error) {
	fileSignature, err := treeSignature(p, []string{project.TOCPath, project.ChaptersDir})
	if err != nil {
		return "", err
	}
	// A sync may create a new revision while preserving identical prose bytes.
	snapshot, err := json.Marshal(struct {
		Chapters     []manuscriptrepo.EvidenceChapter
		Refs         []manuscriptrepo.ParagraphReference
		SceneMarkers []string
	}{chapters, refs, append([]string{}, p.Config.Manuscript.SceneBreakMarkers...)})
	if err != nil {
		return "", err
	}
	return evidenceHash(fileSignature, string(snapshot)), nil
}

func treeSignature(p *project.Project, roots []string) (string, error) {
	paths := []string{}
	for _, root := range roots {
		err := filepath.WalkDir(p.Path(root), func(path string, entry fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) && path == p.Path(root) {
				return nil
			}
			if err != nil {
				return err
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("evidence path must not be a symbolic link: %s", path)
			}
			if !entry.IsDir() {
				if !entry.Type().IsRegular() {
					return fmt.Errorf("evidence path is not a regular file: %s", path)
				}
				paths = append(paths, path)
			}
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, path := range paths {
		rel, err := filepath.Rel(p.Dir, path)
		if err != nil {
			return "", err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		h.Write([]byte(filepath.ToSlash(rel)))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func evidenceHash(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func unsynchronized(p *project.Project, current []*manuscript.Chapter) (bool, error) {
	toc, err := manuscript.LoadTOC(p.Path(project.TOCPath))
	if errors.Is(err, os.ErrNotExist) && len(current) == 0 {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if len(toc.Chapters) != len(current) {
		return true, nil
	}
	byID := map[string]*manuscript.Chapter{}
	for _, ch := range current {
		byID[ch.ID] = ch
	}
	for _, entry := range toc.Chapters {
		old, ok := byID[entry.ID]
		if !ok {
			return true, nil
		}
		ch, err := manuscript.LoadChapter(p.Path(project.ManuscriptDir), entry, p.Config.Manuscript.SceneBreakMarkers)
		if err != nil {
			return true, err
		}
		raw, err := os.ReadFile(p.Path(filepath.Join(project.ManuscriptDir, filepath.FromSlash(entry.File))))
		if err != nil {
			return true, err
		}
		title, _ := manuscript.ParseSource(string(raw), p.Config.Manuscript.SceneBreakMarkers)
		if title != old.Title {
			return true, nil
		}
		if ch.Order != old.Order || ch.Title != old.Title || ch.File != old.File || len(ch.Blocks) != len(old.Blocks) {
			return true, nil
		}
		for i, block := range ch.Blocks {
			if block.Type != old.Blocks[i].Type || block.Text != old.Blocks[i].Text {
				return true, nil
			}
		}
	}
	return false, nil
}

func analysisEvidence(p *project.Project, opts EvidenceOptions) ([]AnalysisEvidence, map[string]string, error) {
	views, err := candidate.Catalog(p.Dir)
	if err != nil {
		return nil, nil, err
	}
	result := []AnalysisEvidence{}
	availability := map[string]string{}
	for _, view := range views {
		record := view.Candidate
		if opts.ChapterID != "" && record.ChapterID != opts.ChapterID {
			continue
		}
		if view.Legacy && record.Kind == "chapter_snapshot" {
			continue
		}
		if !view.Legacy && !view.Effective {
			continue
		}
		freshness := "unknown_legacy_revision_binding"
		candidateID := ""
		if !view.Legacy {
			candidateID = record.ID
			freshness = "requires_freshness_check"
			if opts.CandidateFreshness != nil {
				freshness, err = opts.CandidateFreshness(record)
				if err != nil {
					return nil, nil, err
				}
				if freshness == "" || freshness == "not_evaluated" {
					freshness = "requires_freshness_check"
				}
			}
			availability[record.LogicalKey] = freshness
			switch view.ReviewStatus {
			case "rejected", "stale", "superseded", "draft":
				availability[record.LogicalKey] = "review_" + view.ReviewStatus
			}
		}
		result = append(result, AnalysisEvidence{ID: record.ID, Kind: record.Kind, ChapterID: record.ChapterID, Origin: view.Origin, Freshness: freshness, Trust: "generated_interpretation", Payload: record.Payload, CandidateID: candidateID, LogicalKey: record.LogicalKey, ReviewStatus: view.ReviewStatus, ReviewRevision: view.ReviewRevision, ReviewReplacement: view.ReviewReplacement, SourceSignature: record.SourceSignature, ContextSignature: record.ContextSignature, SelectionSignature: record.SelectionSignature, ContractVersion: record.ContractVersion, InstructionVersion: record.InstructionVersion})
	}
	return result, availability, nil
}

func missingInventory(chapters []string, includeBook bool, availability map[string]string) []MissingAnalysis {
	result := []MissingAnalysis{}
	appendMissing := func(kind, chapterID string) {
		key := kind + ":" + chapterID
		if chapterID == "" {
			key = kind + ":book"
		}
		freshness, published := availability[key]
		if published && freshness == "fresh" {
			return
		}
		reason := "no_revision_bound_output"
		if published {
			reason = "selected_output_" + freshness
		}
		result = append(result, MissingAnalysis{Kind: kind, ChapterID: chapterID, Reason: reason})
	}
	for _, chapter := range chapters {
		for _, kind := range []string{"scene-analysis", "chapter-summary", "character-map", "role-analysis", "semantic-review"} {
			appendMissing(kind, chapter)
		}
	}
	if includeBook && len(chapters) > 0 {
		appendMissing("book-summary", "")
	}
	return result
}
