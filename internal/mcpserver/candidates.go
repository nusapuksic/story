package mcpserver

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/workspace"
)

const (
	candidatePageRecords = 32
	candidatePageBytes   = 96 << 10
	candidateMaxBytes    = 384 << 10
)

type candidateTools struct{ workspace *workspace.Service }

type candidateListArgs struct {
	Kind       string `json:"kind,omitempty" jsonschema:"Filter by a supported analysis goal"`
	ChapterID  string `json:"chapter_id,omitempty" jsonschema:"Filter by exact chapter ID"`
	LogicalKey string `json:"logical_key,omitempty" jsonschema:"Filter by exact logical output key"`
	Cursor     string `json:"cursor,omitempty" jsonschema:"Cursor from the preceding response with the same filters"`
}

type candidateShowArgs struct {
	CandidateID string `json:"candidate_id" jsonschema:"Exact candidate ID from story_analysis_list"`
}

type candidateCompareArgs struct {
	LeftCandidateID  string `json:"left_candidate_id" jsonschema:"Exact candidate ID from story_analysis_list"`
	RightCandidateID string `json:"right_candidate_id" jsonschema:"Exact candidate ID from story_analysis_list"`
}

func (t candidateTools) service(ctx context.Context) (*analysis.Service, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, repo, err := (chapterTools{workspace: t.workspace}).openRepository(ctx)
	if err != nil {
		return nil, err
	}
	if err := repo.Close(); err != nil {
		return nil, err
	}
	return analysis.New(p), nil
}

func (t candidateTools) list(ctx context.Context, input candidateListArgs) (analysis.AnalysisList, error) {
	if len(input.Kind) > 64 || len(input.ChapterID) > 256 || len(input.LogicalKey) > 512 || len(input.Cursor) > 8192 {
		return analysis.AnalysisList{}, invalidRequest("candidate filters or cursor exceed their byte limits")
	}
	if input.Kind != "" && !slices.Contains([]string{"scene-analysis", "chapter-summary", "book-summary", "character-map", "role-analysis", "semantic-review"}, input.Kind) {
		return analysis.AnalysisList{}, invalidRequest("kind must be one of the supported analysis goals")
	}
	svc, err := t.service(ctx)
	if err != nil {
		return analysis.AnalysisList{}, err
	}
	return svc.ListCandidates(analysis.AnalysisListOptions{Kind: input.Kind, ChapterID: input.ChapterID, LogicalKey: input.LogicalKey, Cursor: input.Cursor, MaxRecords: candidatePageRecords, MaxBytes: candidatePageBytes})
}

func (t candidateTools) show(ctx context.Context, input candidateShowArgs) (string, error) {
	if err := validateInputID(input.CandidateID, "candidate_id"); err != nil {
		return "", err
	}
	svc, err := t.service(ctx)
	if err != nil {
		return "", err
	}
	view, err := svc.ShowCandidate(input.CandidateID, candidateMaxBytes)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(view)
	if err != nil {
		return "", err
	}
	if len(data) > candidateMaxBytes {
		return "", problem{Code: "oversized_record", Message: "The candidate exceeds the Story MCP detail limit. Use the local Story CLI to inspect it.", RequiredBytes: len(data), MaxBytes: candidateMaxBytes}
	}
	return string(data), nil
}

func (t candidateTools) compare(ctx context.Context, input candidateCompareArgs) (candidate.Comparison, error) {
	if err := validateInputID(input.LeftCandidateID, "left_candidate_id"); err != nil {
		return candidate.Comparison{}, err
	}
	if err := validateInputID(input.RightCandidateID, "right_candidate_id"); err != nil {
		return candidate.Comparison{}, err
	}
	svc, err := t.service(ctx)
	if err != nil {
		return candidate.Comparison{}, err
	}
	comparison, err := svc.CompareCandidates(input.LeftCandidateID, input.RightCandidateID)
	if err != nil {
		return candidate.Comparison{}, err
	}
	data, err := json.Marshal(comparison)
	if err != nil {
		return candidate.Comparison{}, err
	}
	if len(data) > candidatePageBytes {
		return candidate.Comparison{}, problem{Code: "response_limit", Message: "The candidate comparison exceeds the Story MCP detail limit. Compare a narrower pair with the local Story CLI.", RequiredBytes: len(data), MaxBytes: candidatePageBytes}
	}
	return comparison, nil
}
