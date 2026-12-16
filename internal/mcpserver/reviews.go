package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/nusapuksic/story/internal/review"
	"github.com/nusapuksic/story/internal/workspace"
)

type reviewTools struct{ workspace *workspace.Service }

type reviewListArgs struct {
	Cursor string `json:"cursor,omitempty" jsonschema:"Next cursor from the preceding response"`
}

type reviewShowArgs struct {
	Target string `json:"target" jsonschema:"Exact review target from story_review_list"`
}

func (t reviewTools) service(ctx context.Context) (*review.Service, error) {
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
	return review.Open(p), nil
}

func (t reviewTools) list(ctx context.Context, input reviewListArgs) (review.Page, error) {
	if len(input.Cursor) > 8192 {
		return review.Page{}, invalidRequest("cursor exceeds 8192 bytes")
	}
	svc, err := t.service(ctx)
	if err != nil {
		return review.Page{}, err
	}
	return svc.ListPage(review.PageOptions{Cursor: input.Cursor, MaxRecords: 32, MaxBytes: 96 << 10})
}

func (t reviewTools) show(ctx context.Context, input reviewShowArgs) (string, error) {
	if err := validateInputID(input.Target, "target"); err != nil {
		return "", err
	}
	svc, err := t.service(ctx)
	if err != nil {
		return "", err
	}
	item, err := svc.Show(input.Target)
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		return "", err
	}
	if len(encoded) > candidateMaxBytes {
		return "", problem{Code: "oversized_record", Message: "The review record exceeds the Story MCP detail limit. Use the local Story CLI to inspect it.", RequiredBytes: len(encoded), MaxBytes: candidateMaxBytes}
	}
	return string(encoded), nil
}
