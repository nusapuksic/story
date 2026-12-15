package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/retrieval"
	"github.com/nusapuksic/story/internal/workspace"
)

const sceneGoal = "scene-analysis"

type chapterTools struct{ workspace *workspace.Service }

type noArgs struct{}

type chapterArgs struct {
	ChapterID string `json:"chapter_id" jsonschema:"Exact chapter ID from Story project inspection"`
}

type contextArgs struct {
	ChapterID string `json:"chapter_id" jsonschema:"Exact chapter ID from Story project inspection"`
	Query     string `json:"query,omitempty" jsonschema:"Find all terms in paragraph text, or use * for all paragraphs. Defaults to *"`
	Cursor    string `json:"cursor,omitempty" jsonschema:"The next_cursor from the preceding response, with the same chapter ID and query"`
}

type startArgs struct {
	ChapterID    string `json:"chapter_id" jsonschema:"Exact chapter ID approved by the author"`
	PreviewToken string `json:"preview_token" jsonschema:"Token from the approved chapter's current compile preview"`
}

type chapterDescription struct {
	ID               string `json:"id"`
	Order            int    `json:"order"`
	Title            string `json:"title"`
	TitleTruncated   bool   `json:"title_truncated,omitempty"`
	SourceRevisionID string `json:"source_revision_id"`
}

type inspection struct {
	Initialized               bool                 `json:"initialized"`
	ProjectID                 string               `json:"project_id,omitempty"`
	Title                     string               `json:"title,omitempty"`
	RecoveryRequired          bool                 `json:"recovery_required"`
	StorageUpgradeRequired    bool                 `json:"storage_upgrade_required"`
	ProjectionMissing         bool                 `json:"projection_missing"`
	ProjectionRebuildRequired bool                 `json:"projection_rebuild_required"`
	Chapters                  []chapterDescription `json:"chapters"`
	TotalChapters             int                  `json:"total_chapters"`
	ChaptersComplete          bool                 `json:"chapters_complete"`
}

func (t chapterTools) inspect(ctx context.Context, _ noArgs) (inspection, error) {
	state, err := t.workspace.Inspect()
	if err != nil {
		return inspection{}, err
	}
	result := inspection{
		Initialized: state.Initialized, ProjectID: state.ProjectID, Title: boundedText(state.Title, 512), RecoveryRequired: state.RecoveryRequired,
		StorageUpgradeRequired: state.StorageUpgradeRequired, ProjectionMissing: state.ProjectionMissing,
		ProjectionRebuildRequired: state.ProjectionRebuildRequired, Chapters: []chapterDescription{},
	}
	if !state.Initialized || state.RecoveryRequired || state.StorageUpgradeRequired {
		return result, nil
	}
	_, repo, err := t.openRepository(ctx)
	if errors.Is(err, manuscriptrepo.ErrNotInitialized) {
		return result, nil
	}
	if err != nil {
		return inspection{}, err
	}
	defer repo.Close()
	chapters, _, err := repo.EvidenceSnapshot()
	if err != nil {
		return inspection{}, err
	}
	result.TotalChapters = len(chapters)
	result.ChaptersComplete = len(chapters) <= pageRecords
	for _, chapter := range chapters[:min(len(chapters), pageRecords)] {
		title := boundedText(chapter.Title, 256)
		result.Chapters = append(result.Chapters, chapterDescription{
			ID: chapter.ID, Order: chapter.Order, Title: title, TitleTruncated: title != chapter.Title, SourceRevisionID: chapter.SourceRevisionID,
		})
	}
	return result, nil
}

type manuscriptPage struct {
	ProjectID              string                         `json:"project_id"`
	ChapterID              string                         `json:"chapter_id"`
	Query                  string                         `json:"query"`
	SourceSignature        string                         `json:"source_signature"`
	UnsynchronizedMarkdown bool                           `json:"unsynchronized_markdown"`
	Paragraphs             []retrieval.ManuscriptEvidence `json:"paragraphs"`
	pageInfo
}

type pageInfo struct {
	TotalRecords    int    `json:"total_records"`
	ReturnedRecords int    `json:"returned_records"`
	ReturnedBytes   int    `json:"returned_bytes"`
	ByteAccounting  string `json:"byte_accounting"`
	Complete        bool   `json:"complete"`
	NextCursor      string `json:"next_cursor,omitempty"`
}

const recordByteAccounting = "sum_of_utf8_json_record_bytes_excluding_envelope"

func (t chapterTools) manuscriptContext(ctx context.Context, input contextArgs) (manuscriptPage, error) {
	if err := validateInputID(input.ChapterID, "chapter_id"); err != nil {
		return manuscriptPage{}, err
	}
	query := strings.TrimSpace(input.Query)
	if len(query) > 1024 {
		return manuscriptPage{}, invalidRequest("query exceeds 1024 bytes")
	}
	if query == "" {
		query = "*"
	}
	p, repo, err := t.openRepository(ctx)
	if err != nil {
		return manuscriptPage{}, err
	}
	repo.Close()
	request := retrieval.EvidenceOptions{ChapterID: input.ChapterID, Cursor: input.Cursor, ManuscriptOnly: true, MaxRecords: pageRecords, MaxBytes: pageBytes}
	page, err := retrieval.Retrieve(p, query, request)
	if err != nil {
		return manuscriptPage{}, err
	}
	if page.Limits.TruncationReason == "oversized_record" {
		request.MaxRecords, request.MaxBytes = 1, maxEvidenceBytes
		page, err = retrieval.Retrieve(p, query, request)
		if err != nil {
			return manuscriptPage{}, err
		}
		if page.Limits.TruncationReason == "oversized_record" {
			return manuscriptPage{}, oversizedRecord(0)
		}
	}
	return manuscriptPage{
		ProjectID: page.ProjectID, ChapterID: input.ChapterID, Query: query, SourceSignature: page.SourceSignature,
		UnsynchronizedMarkdown: page.UnsynchronizedMarkdown, Paragraphs: page.ManuscriptEvidence,
		pageInfo: pageInfo{TotalRecords: page.TotalRecords, ReturnedRecords: page.Limits.ReturnedRecords,
			ReturnedBytes: page.Limits.ReturnedBytes, ByteAccounting: recordByteAccounting, Complete: page.NextCursor == "", NextCursor: page.NextCursor},
	}, nil
}

type preview struct {
	ChapterID        string `json:"chapter_id"`
	Goal             string `json:"goal"`
	PreviewToken     string `json:"preview_token,omitempty"`
	SourceSignature  string `json:"source_signature"`
	RequestSignature string `json:"request_signature"`
	TaskCount        int    `json:"task_count"`
	State            string `json:"state"`
	CandidateID      string `json:"candidate_id,omitempty"`
}

func (t chapterTools) plan(ctx context.Context, input chapterArgs) (preview, error) {
	svc, err := t.chapterService(ctx, input.ChapterID)
	if err != nil {
		return preview{}, err
	}
	plan, token, err := svc.Preview(ctx, sceneRequest(input.ChapterID))
	if err != nil {
		return preview{}, err
	}
	if len(plan.SelectionRequired) > 0 {
		return preview{}, analysis.ErrSelectionRequired
	}
	result := preview{ChapterID: input.ChapterID, Goal: sceneGoal, PreviewToken: token, SourceSignature: plan.SourceSignature,
		RequestSignature: plan.RequestSignature, TaskCount: len(plan.Tasks)}
	if len(plan.Outputs) > 0 {
		result.State, result.CandidateID = plan.Outputs[0].State, plan.Outputs[0].CandidateID
	}
	return result, nil
}

type startReceipt struct {
	RunID    string       `json:"run_id"`
	Status   string       `json:"status"`
	Created  bool         `json:"created"`
	NextTask *taskSummary `json:"next_task,omitempty"`
}

func (t chapterTools) start(ctx context.Context, input startArgs) (startReceipt, error) {
	if err := validateInputID(input.PreviewToken, "preview_token"); err != nil {
		return startReceipt{}, err
	}
	svc, err := t.openSceneService(ctx, input.ChapterID)
	if err != nil {
		return startReceipt{}, err
	}
	started, err := svc.StartBound(ctx, sceneRequest(input.ChapterID), input.PreviewToken, checkEvidenceRecord)
	if err != nil {
		return startReceipt{}, err
	}
	return startReceipt{RunID: started.Run.ID, Status: started.Run.Status, Created: started.Created, NextTask: summarizeTask(started.NextTask)}, nil
}

func (t chapterTools) openRepository(ctx context.Context) (*project.Project, *manuscriptrepo.Repository, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	p, err := t.workspace.Open()
	if err != nil {
		return nil, nil, err
	}
	repo, err := manuscriptrepo.OpenReadOnly(p.Path(project.StoryDBPath))
	if err != nil {
		return nil, nil, err
	}
	metadata, err := repo.Metadata()
	if err == nil && metadata.ProjectID != p.Config.ProjectID {
		err = project.ErrInvalidProject
	}
	if err != nil {
		repo.Close()
		return nil, nil, err
	}
	return p, repo, nil
}

func (t chapterTools) openSceneService(ctx context.Context, chapterID string) (*analysis.Service, error) {
	if err := validateInputID(chapterID, "chapter_id"); err != nil {
		return nil, err
	}
	p, repo, err := t.openRepository(ctx)
	if err != nil {
		return nil, err
	}
	repo.Close()
	return analysis.New(p), nil
}

func (t chapterTools) chapterService(ctx context.Context, chapterID string) (*analysis.Service, error) {
	if err := validateInputID(chapterID, "chapter_id"); err != nil {
		return nil, err
	}
	p, repo, err := t.openRepository(ctx)
	if err != nil {
		return nil, err
	}
	defer repo.Close()
	chapters, _, err := repo.EvidenceSnapshot()
	if err != nil {
		return nil, err
	}
	for _, chapter := range chapters {
		if chapter.ID == chapterID {
			return analysis.New(p), nil
		}
	}
	return nil, retrieval.ErrChapterNotFound
}

func sceneRequest(chapterID string) analysis.Request {
	return analysis.Request{Goals: []string{sceneGoal}, ChapterID: chapterID}
}

func invalidRequest(message string) problem {
	return problem{Code: "invalid_request", Message: message}
}

func validateInputID(value, field string) error {
	if value == "" || len(value) > 256 || strings.TrimSpace(value) != value {
		return invalidRequest(field + " must be a nonempty identifier of at most 256 bytes")
	}
	return nil
}

func checkEvidenceRecord(ref manuscriptrepo.ParagraphReference) error {
	data, err := json.Marshal(ref)
	if err != nil {
		return err
	}
	if len(data) > maxEvidenceBytes {
		return oversizedRecord(len(data))
	}
	return nil
}

func oversizedRecord(required int) problem {
	return problem{Code: "oversized_record", Message: "A single paragraph exceeds the Story MCP evidence record limit. Use the local Story CLI to inspect it.",
		RequiredBytes: required, MaxBytes: maxEvidenceBytes}
}
