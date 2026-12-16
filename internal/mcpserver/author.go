package mcpserver

import (
	"context"

	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/workspace"
)

const (
	authorPageRecords = 32
	authorPageBytes   = 96 << 10
)

type authorTools struct{ workspace *workspace.Service }

type authorListArgs struct {
	Cursor string `json:"cursor,omitempty" jsonschema:"Next cursor from the preceding response"`
}

type authorHistoryArgs struct {
	EntryID string `json:"entry_id" jsonschema:"Exact author context entry ID"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"Next cursor from the preceding history response"`
}

func (t authorTools) list(ctx context.Context, input authorListArgs) (authorcontext.Page, error) {
	if len(input.Cursor) > 8192 {
		return authorcontext.Page{}, invalidRequest("cursor exceeds 8192 bytes")
	}
	if err := t.checkProject(ctx); err != nil {
		return authorcontext.Page{}, err
	}
	page, err := authorcontext.ListPage(t.workspace.Root, authorcontext.PageOptions{Cursor: input.Cursor, MaxRecords: authorPageRecords, MaxBytes: authorPageBytes})
	return page, err
}

func (t authorTools) history(ctx context.Context, input authorHistoryArgs) (authorcontext.Page, error) {
	if err := validateInputID(input.EntryID, "entry_id"); err != nil {
		return authorcontext.Page{}, err
	}
	if len(input.Cursor) > 8192 {
		return authorcontext.Page{}, invalidRequest("cursor exceeds 8192 bytes")
	}
	if err := t.checkProject(ctx); err != nil {
		return authorcontext.Page{}, err
	}
	page, err := authorcontext.HistoryPage(t.workspace.Root, input.EntryID, authorcontext.PageOptions{Cursor: input.Cursor, MaxRecords: authorPageRecords, MaxBytes: authorPageBytes})
	return page, err
}

func (t authorTools) checkProject(ctx context.Context) error {
	_, repo, err := (chapterTools{workspace: t.workspace}).openRepository(ctx)
	if err != nil {
		return err
	}
	return repo.Close()
}
