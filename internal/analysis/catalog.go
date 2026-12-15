package analysis

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/retrieval"
	"github.com/nusapuksic/story/internal/reviewlog"
)

const DefaultAnalysisBytes = 1024 * 1024
const MaxAnalysisBytes = 32 * 1024 * 1024

type AnalysisListOptions struct {
	Kind, ChapterID, LogicalKey, Cursor string
	MaxRecords, MaxBytes                int
}
type CandidateSummary struct {
	ID                string `json:"id"`
	LogicalKey        string `json:"logical_key"`
	Kind              string `json:"kind"`
	ChapterID         string `json:"chapter_id,omitempty"`
	ParentID          string `json:"parent_id,omitempty"`
	PayloadHash       string `json:"payload_hash"`
	Effective         bool   `json:"effective"`
	Legacy            bool   `json:"legacy"`
	Freshness         string `json:"freshness"`
	ReviewStatus      string `json:"review_status"`
	SelectionRevision string `json:"selection_revision,omitempty"`
}
type AnalysisList struct {
	Items            []CandidateSummary `json:"items"`
	NextCursor       string             `json:"next_cursor,omitempty"`
	Truncated        bool               `json:"truncated"`
	ReturnedRecords  int                `json:"returned_records"`
	ReturnedBytes    int                `json:"returned_bytes"`
	MaxRecords       int                `json:"max_records"`
	MaxBytes         int                `json:"max_bytes"`
	TruncationReason string             `json:"truncation_reason,omitempty"`
}
type catalogCursor struct {
	Version   int    `json:"v"`
	Signature string `json:"signature"`
	Request   string `json:"request"`
	Offset    int    `json:"offset"`
}

func (s *Service) catalogSignature() (string, error) {
	source, err := retrieval.SourceSignature(s.Project)
	if err != nil {
		return "", err
	}
	context, err := authorcontext.Signature(s.Project.Dir)
	if err != nil {
		return "", err
	}
	parts := []string{source, context}
	for _, path := range []string{candidate.Path, candidate.SelectionsPath, "reviews/decisions.jsonl"} {
		data, err := os.ReadFile(s.Project.Path(path))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parts = append(parts, path, string(data))
	}
	views, err := candidate.Catalog(s.Project.Dir)
	if err != nil {
		return "", err
	}
	for _, view := range views {
		if view.Legacy {
			parts = append(parts, view.Candidate.ID)
		}
	}
	return hashParts(parts...), nil
}

func (s *Service) CandidateFreshness(record candidate.Record) (string, error) {
	repo, err := s.readRepository()
	if err != nil {
		return "", err
	}
	defer repo.Close()
	task, err := repo.TaskByID(record.TaskID)
	if err != nil {
		return "invalid", nil
	}
	c, err := validateRecordTaskBinding(record, task)
	if err != nil {
		return "invalid", nil
	}
	status, err := repo.Status(task.RunID)
	if err != nil {
		return "", err
	}
	resolver, err := s.resolverMode(repo, "", c.ContextSignature, status.Run.PlanVersion == PlanVersion)
	if err == nil {
		_, err = resolver.validateTask(c, false)
	}
	if err != nil {
		if errors.Is(err, ErrStaleInputs) || errors.Is(err, ErrStaleContext) || errors.Is(err, ErrMissingPrerequisite) || errors.Is(err, ErrSelectionRequired) {
			return "stale", nil
		}
		return "", err
	}
	return "fresh", nil
}

func (s *Service) Context(query string, opts retrieval.EvidenceOptions) (retrieval.EvidenceResponse, error) {
	opts.CandidateFreshness = s.CandidateFreshness
	return retrieval.Retrieve(s.Project, query, opts)
}

func (s *Service) ShowCandidate(id string, maxBytes int) (candidate.View, error) {
	if maxBytes == 0 {
		maxBytes = DefaultAnalysisBytes
	}
	if maxBytes < 1 || maxBytes > MaxAnalysisBytes {
		return candidate.View{}, errors.New("invalid analysis byte limit")
	}
	before, err := s.catalogSignature()
	if err != nil {
		return candidate.View{}, err
	}
	views, err := candidate.Catalog(s.Project.Dir)
	if err != nil {
		return candidate.View{}, err
	}
	for _, view := range views {
		if view.Candidate.ID == id {
			if !view.Legacy {
				view.Freshness, err = s.CandidateFreshness(view.Candidate)
				if err != nil {
					return candidate.View{}, err
				}
			}
			data, err := json.Marshal(view)
			if err != nil {
				return candidate.View{}, err
			}
			if len(data) > maxBytes {
				return candidate.View{}, fmt.Errorf("analysis record requires %d bytes; increase --max-bytes (maximum %d)", len(data), MaxAnalysisBytes)
			}
			after, err := s.catalogSignature()
			if err != nil {
				return candidate.View{}, err
			}
			if after != before {
				return candidate.View{}, retrieval.ErrStaleCursor
			}
			return view, nil
		}
	}
	return candidate.View{}, candidate.ErrNotFound
}

func (s *Service) ListCandidates(opts AnalysisListOptions) (AnalysisList, error) {
	if opts.MaxRecords == 0 {
		opts.MaxRecords = 20
	}
	if opts.MaxBytes == 0 {
		opts.MaxBytes = DefaultAnalysisBytes
	}
	if opts.MaxRecords < 1 || opts.MaxRecords > 1000 || opts.MaxBytes < 1 || opts.MaxBytes > MaxAnalysisBytes {
		return AnalysisList{}, errors.New("analysis limits require 1..1000 records and 1..33554432 bytes")
	}
	signature, err := s.catalogSignature()
	if err != nil {
		return AnalysisList{}, err
	}
	request := hashParts(opts.Kind, opts.ChapterID, opts.LogicalKey)
	cursor := catalogCursor{Version: 1, Signature: signature, Request: request}
	if opts.Cursor != "" {
		if len(opts.Cursor) > 8192 {
			return AnalysisList{}, retrieval.ErrInvalidCursor
		}
		data, err := base64.RawURLEncoding.DecodeString(opts.Cursor)
		if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.Version != 1 || cursor.Request != request || cursor.Offset < 0 {
			return AnalysisList{}, retrieval.ErrInvalidCursor
		}
		if cursor.Signature != signature {
			return AnalysisList{}, retrieval.ErrStaleCursor
		}
	}
	views, err := candidate.Catalog(s.Project.Dir)
	if err != nil {
		return AnalysisList{}, err
	}
	filtered := []candidate.View{}
	for _, view := range views {
		r := view.Candidate
		if opts.Kind != "" && opts.Kind != r.Kind || opts.ChapterID != "" && opts.ChapterID != r.ChapterID || opts.LogicalKey != "" && opts.LogicalKey != r.LogicalKey {
			continue
		}
		filtered = append(filtered, view)
	}
	if cursor.Offset > len(filtered) {
		return AnalysisList{}, retrieval.ErrInvalidCursor
	}
	result := AnalysisList{Items: []CandidateSummary{}, MaxRecords: opts.MaxRecords, MaxBytes: opts.MaxBytes}
	next := cursor.Offset
	for ; next < len(filtered); next++ {
		view := filtered[next]
		r := view.Candidate
		if !view.Legacy {
			view.Freshness, err = s.CandidateFreshness(r)
			if err != nil {
				return AnalysisList{}, err
			}
		}
		item := CandidateSummary{ID: r.ID, LogicalKey: r.LogicalKey, Kind: r.Kind, ChapterID: r.ChapterID, ParentID: r.ParentID, PayloadHash: r.PayloadHash, Effective: view.Effective, Legacy: view.Legacy, Freshness: view.Freshness, ReviewStatus: view.ReviewStatus, SelectionRevision: view.SelectionRevision}
		data, _ := json.Marshal(item)
		if len(result.Items) == opts.MaxRecords {
			result.TruncationReason = "record_limit"
			break
		}
		if result.ReturnedBytes+len(data) > opts.MaxBytes {
			result.TruncationReason = "byte_limit"
			if len(result.Items) == 0 {
				result.TruncationReason = "oversized_record"
			}
			break
		}
		result.Items = append(result.Items, item)
		result.ReturnedBytes += len(data)
	}
	result.ReturnedRecords = len(result.Items)
	if next < len(filtered) {
		result.Truncated = true
		cursor.Offset = next
		data, _ := json.Marshal(cursor)
		result.NextCursor = base64.RawURLEncoding.EncodeToString(data)
	}
	after, err := s.catalogSignature()
	if err != nil {
		return AnalysisList{}, err
	}
	if after != signature {
		return AnalysisList{}, retrieval.ErrStaleCursor
	}
	return result, nil
}

func (s *Service) CompareCandidates(leftID, rightID string) (candidate.Comparison, error) {
	before, err := s.catalogSignature()
	if err != nil {
		return candidate.Comparison{}, err
	}
	left, err := s.ShowCandidate(leftID, MaxAnalysisBytes)
	if err != nil {
		return candidate.Comparison{}, err
	}
	right, err := s.ShowCandidate(rightID, MaxAnalysisBytes)
	if err != nil {
		return candidate.Comparison{}, err
	}
	comparison, err := candidate.CompareViews(left, right)
	if err != nil {
		return candidate.Comparison{}, err
	}
	after, err := s.catalogSignature()
	if err != nil {
		return candidate.Comparison{}, err
	}
	if after != before {
		return candidate.Comparison{}, retrieval.ErrStaleCursor
	}
	return comparison, nil
}

func (s *Service) SelectCandidate(id, expectedID, expectedRevision, baseHash, note string) (candidate.Selection, error) {
	unlock, err := reviewlog.LockProject(s.Project.Dir)
	if err != nil {
		return candidate.Selection{}, err
	}
	defer unlock()
	repo, err := s.repository()
	if err != nil {
		return candidate.Selection{}, err
	}
	defer repo.Close()
	if err := s.replayPublications(repo, ""); err != nil {
		return candidate.Selection{}, err
	}
	records, err := candidate.Load(s.Project.Dir)
	if err != nil {
		return candidate.Selection{}, err
	}
	for _, record := range records {
		if record.ID == id {
			task, err := repo.TaskByID(record.TaskID)
			if err != nil {
				return candidate.Selection{}, err
			}
			if _, err := validateRecordTaskBinding(record, task); err != nil {
				return candidate.Selection{}, err
			}
			break
		}
	}
	return candidate.SelectLocked(s.Project.Dir, id, expectedID, expectedRevision, baseHash, note)
}
