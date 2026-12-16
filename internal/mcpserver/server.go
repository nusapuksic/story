// Package mcpserver exposes Story's provider-free analysis workflow over stdio.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/pathpolicy"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/recovery"
	"github.com/nusapuksic/story/internal/retrieval"
	"github.com/nusapuksic/story/internal/review"
	"github.com/nusapuksic/story/internal/reviewlog"
	"github.com/nusapuksic/story/internal/store"
	"github.com/nusapuksic/story/internal/workspace"
)

const (
	apiVersion       = "story-agent-api-v1"
	maxFrameBytes    = 2 << 20
	maxRequestID     = 1024
	maxErrorText     = 1024
	maxEvidenceBytes = 384 << 10
	pageBytes        = 96 << 10
	pageRecords      = 64
)

// Serve runs a single workspace-bound stdio session. Discovery does not open
// the project. Every byte sent to out belongs to an MCP frame.
func Serve(ctx context.Context, ws *workspace.Service, in io.ReadCloser, out io.WriteCloser) error {
	return newServer(ws).Run(ctx, &mcp.IOTransport{
		Reader: in, Writer: frameWriter{out}, MaxLineLength: maxFrameBytes - 1,
	})
}

func newServer(ws *workspace.Service) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "story", Version: "0.2.0"}, &mcp.ServerOptions{
		SupportedProtocolVersions: []string{"2025-11-25", "2025-06-18"},
	})
	server.AddReceivingMiddleware(limitResult)
	tools := chapterTools{workspace: ws}
	addTool(server, "story_project_inspect", "Inspect the bound Story project and discover chapter IDs from its synchronized manuscript.", true, tools.inspect)
	addTool(server, "story_context", "Read synchronized manuscript evidence for one chapter. Follow next_cursor to read all matching paragraphs and cite exact revision triples.", true, tools.manuscriptContext)
	addTool(server, "story_compile_plan", "Preview one or more supported analysis goals. Omit chapter_id for whole-manuscript scope. Review goal, scope and prerequisite expansion with the author before starting.", true, tools.plan)
	addTool(server, "story_compile_start", "Start or recover an author-approved analysis run using the exact goals, scope options and preview_token returned by story_compile_plan.", false, tools.start)
	addTool(server, "story_tasks_next", "Resume a known multi-task analysis run and return its outstanding task, issuing the next ready task if needed.", false, tools.next)
	addTool(server, "story_tasks_read", "Read an issued analysis task. Read its first-page contract and all pages of exact historical evidence before submitting.", true, tools.read)
	addTool(server, "story_tasks_submit", "Submit a result for the issued task. Retries must reuse the exact original submission_json string and idempotency key.", false, tools.submit)
	addTool(server, "story_tasks_status", "Read a known analysis run's status and bounded task summaries without issuing work.", true, tools.status)
	candidates := candidateTools{workspace: ws}
	addTool(server, "story_analysis_list", "List bounded candidate summaries with freshness and selection status. Follow next_cursor when present.", true, candidates.list)
	addTool(server, "story_analysis_show", "Read one bounded candidate including its exact source evidence and independent review status.", true, candidates.show)
	addTool(server, "story_analysis_compare", "Compare two candidates on deterministic factual fields. This does not rank their literary quality.", true, candidates.compare)
	author := authorTools{workspace: ws}
	addTool(server, "story_author_context_list", "Read a bounded page of the author's declarations. These records describe intent and rules, not manuscript evidence.", true, author.list)
	addTool(server, "story_author_context_history", "Read a bounded immutable history page for one author declaration.", true, author.history)
	reviews := reviewTools{workspace: ws}
	addTool(server, "story_review_list", "List bounded review summaries with exact base hashes and revisions. Use these values when requesting an author decision.", true, reviews.list)
	addTool(server, "story_review_show", "Read one bounded review record and its current status before an author decision.", true, reviews.show)
	return server
}

type envelope[T any] struct {
	APIVersion string `json:"api_version"`
	Data       T      `json:"data"`
}

func addTool[In, Out any](server *mcp.Server, name, description string, readOnly bool, handler func(context.Context, In) (Out, error)) {
	closedWorld := false
	mcp.AddTool(server, &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{
		ReadOnlyHint: readOnly, OpenWorldHint: &closedWorld,
	}}, func(ctx context.Context, _ *mcp.CallToolRequest, input In) (*mcp.CallToolResult, envelope[Out], error) {
		if err := ctx.Err(); err != nil {
			return errorResult(classifyError(err, readOnly)), envelope[Out]{}, nil
		}
		data, err := handler(ctx, input)
		if err != nil {
			return errorResult(classifyError(err, readOnly)), envelope[Out]{}, nil
		}
		return nil, envelope[Out]{APIVersion: apiVersion, Data: data}, nil
	})
}

// The SDK emits one complete newline-delimited frame per Write. This boundary
// also caps SDK-generated replies and any batch, outside individual tools.
type frameWriter struct{ io.WriteCloser }

func (w frameWriter) Write(frame []byte) (int, error) {
	if len(frame) > maxFrameBytes {
		return 0, errors.New("Story MCP response exceeds the frame limit")
	}
	return w.WriteCloser.Write(frame)
}

func limitResult(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		// Reserve space for the exact response ID before executing a mutation.
		if id, ok := req.GetID().Raw().(string); ok && len(id) > maxRequestID {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: "Story MCP request ID exceeds the byte limit"}
		}
		result, err := next(ctx, method, req)
		if _, ok := result.(*mcp.CallToolResult); !ok || err != nil {
			return result, err
		}
		raw, err := json.Marshal(result)
		if err != nil {
			return nil, err
		}
		frame, err := jsonrpc.EncodeMessage(&jsonrpc.Response{ID: req.GetID(), Result: raw})
		if err != nil {
			return nil, err
		}
		if len(frame)+1 > maxFrameBytes {
			return errorResult(problem{Code: "response_limit", Message: "The encoded response exceeds the Story MCP frame limit."}), nil
		}
		return result, nil
	}
}

type problem struct {
	Code          string   `json:"code"`
	Message       string   `json:"message"`
	RequiredBytes int      `json:"required_bytes,omitempty"`
	MaxBytes      int      `json:"max_bytes,omitempty"`
	RunIDs        []string `json:"run_ids,omitempty"`
}

func (p problem) Error() string { return p.Message }

func errorResult(p problem) *mcp.CallToolResult {
	data := struct {
		APIVersion string  `json:"api_version"`
		Error      problem `json:"error"`
	}{APIVersion: apiVersion, Error: p}
	text, _ := json.Marshal(data)
	return &mcp.CallToolResult{IsError: true, StructuredContent: data, Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}
}

func classifyError(err error, readOnly bool) problem {
	var known problem
	if errors.As(err, &known) {
		return known
	}
	var pending *analysis.PendingPublicationsError
	if errors.As(err, &pending) {
		result := problem{Code: "operation_incomplete", Message: "Story found unfinished publication. Inspect and resume these runs before planning again. Use the local Story CLI for runs outside this tool's scope."}
		for _, id := range pending.RunIDs[:min(8, len(pending.RunIDs))] {
			if validateInputID(id, "run_id") == nil {
				result.RunIDs = append(result.RunIDs, id)
			}
		}
		return result
	}
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return problem{Code: "cancelled", Message: "The request was cancelled."}
	case errors.Is(err, pathpolicy.ErrPathNotAllowed):
		return problem{Code: "path_not_allowed", Message: "A project path is outside its permitted location."}
	case errors.Is(err, project.ErrInvalidProject), errors.Is(err, manuscriptrepo.ErrNotInitialized):
		return problem{Code: "invalid_project", Message: "The bound project is missing or invalid. Inspect it and use the local Story CLI to prepare it."}
	case errors.Is(err, recovery.ErrRecoveryRequired):
		return problem{Code: "recovery_required", Message: "Use the local Story CLI to recover the project before continuing."}
	case errors.Is(err, manuscriptrepo.ErrStorageUpgradeRequired), errors.Is(err, manuscriptrepo.ErrUnsupportedSchema):
		return problem{Code: "storage_upgrade_required", Message: "The bound project's durable storage requires a compatible Story CLI and explicit upgrade."}
	case errors.Is(err, store.ErrProjectionMissing), errors.Is(err, store.ErrProjectionUpgradeRequired):
		return problem{Code: "projection_missing", Message: "Rebuild the project's projection with the local Story CLI."}
	case errors.Is(err, reviewlog.ErrProjectBusy):
		return problem{Code: "project_busy", Message: "Another operation holds the Story project mutation lock."}
	case errors.Is(err, retrieval.ErrInvalidCursor):
		return problem{Code: "invalid_cursor", Message: "This cursor does not match the requested page. Restart without a cursor."}
	case errors.Is(err, retrieval.ErrStaleCursor):
		return problem{Code: "stale_cursor", Message: "The underlying view changed. Restart without a cursor."}
	case errors.Is(err, candidate.ErrNotFound), errors.Is(err, authorcontext.ErrNotFound):
		return problem{Code: "not_found", Message: "Story could not find the requested record in this project."}
	case errors.Is(err, review.ErrConflict):
		return problem{Code: "conflict", Message: "The review base or revision changed. Read the current review record again."}
	case errors.Is(err, authorcontext.ErrInvalidCursor):
		return problem{Code: "invalid_cursor", Message: "This author-history cursor does not match the request. Restart without a cursor."}
	case errors.Is(err, authorcontext.ErrStaleCursor):
		return problem{Code: "stale_cursor", Message: "Author context changed. Restart without a cursor."}
	case errors.Is(err, analysis.ErrStalePlan):
		return problem{Code: "stale_plan", Message: "The approved preview changed. Read a fresh preview and confirm its scope."}
	case errors.Is(err, analysis.ErrOperationIncomplete):
		return problem{Code: "operation_incomplete", Message: "Story found unfinished publication. Inspect the known run and resume it before planning again."}
	case errors.Is(err, analysis.ErrScopeExpansion):
		return problem{Code: "required_scope_expansion", Message: "The plan requires broader chapter scope. Obtain author approval, then request a new plan with expand_scope enabled."}
	case errors.Is(err, analysis.ErrEvidenceBudget):
		return problem{Code: "evidence_limit", Message: "A planned task exceeds the configured evidence budget."}
	case errors.Is(err, analysis.ErrSelectionRequired):
		return problem{Code: "selection_required", Message: "Resolve the existing candidate selection with the local Story CLI before continuing."}
	case errors.Is(err, analysis.ErrStaleInputs), errors.Is(err, analysis.ErrStaleContext), errors.Is(err, analysis.ErrNotSynchronized):
		return problem{Code: "stale_inputs", Message: "The issued input revisions are stale or the chapter is unsynchronized. Inspect the project and reconcile it through the local Story CLI."}
	case errors.Is(err, manuscriptrepo.ErrNotFound), errors.Is(err, retrieval.ErrChapterNotFound):
		return problem{Code: "not_found", Message: "Story could not find the requested record in this project."}
	case errors.Is(err, manuscriptrepo.ErrSignatureConflict), errors.Is(err, manuscriptrepo.ErrInvalidState):
		return problem{Code: "conflict", Message: "The operation conflicts with durable task state or reuses an existing idempotency key with different bytes."}
	case errors.Is(err, analysis.ErrInvalidSubmission):
		return problem{Code: "invalid_submission", Message: boundedText(err.Error(), maxErrorText)}
	case readOnly:
		return problem{Code: "internal_error", Message: "Story could not complete the read. Inspect the bound project with the local Story CLI."}
	default:
		return problem{Code: "operation_incomplete", Message: "Story could not confirm the write outcome. Inspect the known run or task before retrying."}
	}
}

func boundedText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	value = value[:limit]
	for !utf8.ValidString(value) {
		value = value[:len(value)-1]
	}
	return value
}
