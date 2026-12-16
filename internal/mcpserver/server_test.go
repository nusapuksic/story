package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nusapuksic/story/internal/analysis"
	"github.com/nusapuksic/story/internal/authorcontext"
	"github.com/nusapuksic/story/internal/candidate"
	"github.com/nusapuksic/story/internal/ids"
	"github.com/nusapuksic/story/internal/importmd"
	"github.com/nusapuksic/story/internal/manuscriptrepo"
	"github.com/nusapuksic/story/internal/project"
	"github.com/nusapuksic/story/internal/reviewlog"
	"github.com/nusapuksic/story/internal/store"
	"github.com/nusapuksic/story/internal/workspace"
)

func TestReadCatalogToolsReturnFixtureIdentities(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	p, err := project.Init(root, project.InitOptions{Title: "Catalog fixture"})
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "chapter.md")
	if err := os.WriteFile(source, []byte("# Arrival\n\nMara finds a key.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := importmd.Run(p, source, importmd.Options{SingleChapter: true}); err != nil {
		t.Fatal(err)
	}
	repo, err := manuscriptrepo.OpenReadOnly(p.Path(project.StoryDBPath))
	if err != nil {
		t.Fatal(err)
	}
	_, refs, err := repo.EvidenceSnapshot()
	if closeErr := repo.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	ref := refs[0]
	citations := []candidate.Citation{{ParagraphID: ref.ParagraphID, ParagraphRevisionID: ref.ParagraphRevisionID, SourceRevisionID: ref.SourceRevisionID}}
	payload, _ := json.Marshal(map[string]any{"version": "story-task-result-v1", "kind": "chapter-summary", "outcome": "supported", "citations": citations, "payload": map[string]any{"summary": "Mara finds a brass key.", "claims": []any{map[string]any{"statement": "Mara finds a brass key.", "evidence": citations}}}})
	unlock, err := reviewlog.LockProject(root)
	if err != nil {
		t.Fatal(err)
	}
	record, _, err := candidate.PublishLocked(root, candidate.Input{LogicalKey: "chapter-summary:ch-0001", Kind: "chapter-summary", ChapterID: "ch-0001", RunID: ids.NewCompileRunID(), TaskID: ids.NewTaskID(), TaskSignature: "catalog-test-signature", SourceSignature: "catalog-test-source", SelectionSignature: "catalog-test-selection", ContractVersion: "story-task-v1", InstructionVersion: "story-analysis-v1", SubmissionKey: "catalog-test-key", Submission: string(payload), Contract: json.RawMessage(`{"version":"story-task-v1"}`), Payload: payload, Citations: citations})
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	author, err := authorcontext.Apply(root, authorcontext.Proposal{Action: "create", Kind: "intent", Text: "Mara keeps the key."}, authorcontext.Authorization{Actor: "author", Source: "test fixture instruction"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.New(root, workspace.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := newServer(ws)
	ct, st := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"story_analysis_list", map[string]any{}, record.ID},
		{"story_analysis_show", map[string]any{"candidate_id": record.ID}, record.ID},
		{"story_author_context_list", map[string]any{}, author.ID},
		{"story_author_context_history", map[string]any{"entry_id": author.ID}, author.RevisionID},
		{"story_review_list", map[string]any{}, "candidate:" + record.ID},
		{"story_review_show", map[string]any{"target": "candidate:" + record.ID}, "candidate:" + record.ID},
	} {
		result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.name, Arguments: tc.args})
		if err != nil || result.IsError {
			t.Fatalf("%s = %+v, %v", tc.name, result, err)
		}
		encoded, err := json.Marshal(result.StructuredContent)
		if err != nil || !strings.Contains(string(encoded), tc.want) {
			t.Fatalf("%s response missing %q: %s (%v)", tc.name, tc.want, encoded, err)
		}
	}
}

func TestFullBookAnalysisRunsAllGoalsThroughSequentialMCPTasks(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	p, err := project.Init(root, project.InitOptions{Title: "Full book fixture"})
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "manuscript.md")
	manuscript := `# The Harbor

Mara finds a blue key.

She opens the harbor gate.

# The Tower

Mara carries the key upstairs.

The keeper welcomes her.

# The Market

Mara asks the merchant for directions.

The merchant points north.

# The Garden

Mara finds a silver bell.

The gardener follows her.

# The Bridge

Mara crosses the old bridge.

The river is high.

# The Library

Mara reads the keeper's note.

The note names the northern door.

# The Gatehouse

Mara returns with the blue key.

The keeper opens the final gate.
`
	if err := os.WriteFile(source, []byte(manuscript), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := importmd.Run(p, source, importmd.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := store.Rebuild(p); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.New(root, workspace.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := newServer(ws)
	ct, st := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	call := func(name string, args map[string]any, out any) *mcp.CallToolResult {
		t.Helper()
		result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if result.IsError {
			return result
		}
		encoded, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatalf("marshal %s result: %v", name, err)
		}
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(encoded, &envelope); err != nil {
			t.Fatalf("decode %s envelope %s: %v", name, encoded, err)
		}
		if out != nil {
			if err := json.Unmarshal(envelope.Data, out); err != nil {
				t.Fatalf("decode %s data %s: %v", name, envelope.Data, err)
			}
		}
		return result
	}

	var expansion preview
	if result := call("story_compile_plan", map[string]any{"goals": []string{"book-summary"}, "chapter_id": "ch-0001"}, &expansion); result.IsError {
		t.Fatalf("chapter-local book-summary plan = %+v", result.StructuredContent)
	}
	if expansion.RequiredScopeExpansion == nil || expansion.RequiredScopeExpansion.RequiredChapterCount != 7 || expansion.PreviewToken != "" {
		t.Fatalf("book-summary prerequisite expansion = %+v", expansion)
	}
	var expanded preview
	if result := call("story_compile_plan", map[string]any{"goals": []string{"book-summary"}, "chapter_id": "ch-0001", "expand_scope": true}, &expanded); result.IsError {
		t.Fatalf("approved book-summary expansion plan = %+v", result.StructuredContent)
	}
	if expanded.RequiredScopeExpansion != nil || !expanded.ScopeExpanded || expanded.RequestedChapterCount != 1 || expanded.SearchedChapterCount != 7 || expanded.PreviewToken == "" {
		t.Fatalf("authorized book-summary expansion = %+v", expanded)
	}

	planArgs := map[string]any{"all_goals": true}
	var planned preview
	if result := call("story_compile_plan", planArgs, &planned); result.IsError {
		t.Fatalf("whole-book plan = %+v", result.StructuredContent)
	}
	if planned.Scope != "whole_manuscript" || len(planned.Goals) != len(analysis.Goals()) || planned.RequestedChapterCount != 7 || planned.SearchedChapterCount != 7 || planned.TaskCount <= statusTaskLimit || planned.PreviewToken == "" {
		t.Fatalf("whole-book all-goal plan = %+v", planned)
	}

	wrongArgs := map[string]any{"all_goals": true, "force": true, "preview_token": planned.PreviewToken}
	wrong := call("story_compile_start", wrongArgs, nil)
	wrongText := ""
	if len(wrong.Content) > 0 {
		if text, ok := wrong.Content[0].(*mcp.TextContent); ok {
			wrongText = text.Text
		}
	}
	if !wrong.IsError || !strings.Contains(wrongText, "stale_plan") {
		t.Fatalf("changed request start = error=%t content=%q", wrong.IsError, wrongText)
	}

	startArgs := map[string]any{"all_goals": true, "preview_token": planned.PreviewToken}
	var started startReceipt
	if result := call("story_compile_start", startArgs, &started); result.IsError {
		t.Fatalf("whole-book start = %+v", result.StructuredContent)
	}
	if started.RunID == "" || started.NextTask == nil || started.Status == "" {
		t.Fatalf("whole-book start receipt = %+v", started)
	}
	var initialStatus runStatus
	if result := call("story_tasks_status", map[string]any{"run_id": started.RunID}, &initialStatus); result.IsError {
		t.Fatalf("initial full-book status = %+v", result.StructuredContent)
	}
	if initialStatus.TaskSummariesComplete || initialStatus.NextCursor == "" || len(initialStatus.Tasks) != statusTaskLimit {
		t.Fatalf("initial paged full-book status = %+v", initialStatus)
	}

	var resumed nextReceipt
	if result := call("story_tasks_next", map[string]any{"run_id": started.RunID}, &resumed); result.IsError {
		t.Fatalf("resume issued full-book task = %+v", result.StructuredContent)
	}
	if resumed.NextTask == nil || resumed.NextTask.TaskID != started.NextTask.TaskID {
		t.Fatalf("resume changed outstanding task: start=%+v resume=%+v", started.NextTask, resumed.NextTask)
	}
	var issued taskPage
	if result := call("story_tasks_read", map[string]any{"task_id": resumed.NextTask.TaskID}, &issued); result.IsError {
		t.Fatalf("read full-book task = %+v", result.StructuredContent)
	}
	if issued.Contract == nil || issued.Contract.Kind != "scene-analysis" || len(issued.Evidence) < 2 || !issued.Complete {
		t.Fatalf("first full-book task page = %+v", issued)
	}
	citations := make([]candidate.Citation, 0, len(issued.Evidence))
	for _, ref := range issued.Evidence {
		citations = append(citations, candidate.Citation{ParagraphID: ref.ParagraphID, ParagraphRevisionID: ref.ParagraphRevisionID, SourceRevisionID: ref.SourceRevisionID})
	}
	submission, err := json.Marshal(map[string]any{
		"version": "story-task-result-v1", "kind": "scene-analysis", "outcome": "supported", "citations": citations,
		"payload": map[string]any{"scenes": []any{map[string]any{
			"start_paragraph_id": issued.Evidence[0].ParagraphID, "end_paragraph_id": issued.Evidence[len(issued.Evidence)-1].ParagraphID,
			"title": "The encounter", "summary": "Mara uses the blue key to open the harbor gate.", "evidence": citations,
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result := call("story_tasks_submit", map[string]any{"task_id": issued.Task.TaskID, "idempotency_key": "full-book-scene-one", "submission_json": string(submission)}, nil); result.IsError {
		t.Fatalf("submit full-book task = %+v", result.StructuredContent)
	}
	var next nextReceipt
	if result := call("story_tasks_next", map[string]any{"run_id": started.RunID}, &next); result.IsError {
		t.Fatalf("advance full-book run = %+v", result.StructuredContent)
	}
	if next.NextTask == nil || next.NextTask.TaskID == issued.Task.TaskID {
		t.Fatalf("full-book run did not advance to another task: %+v", next)
	}
	staleStatus := call("story_tasks_status", map[string]any{"run_id": started.RunID, "cursor": initialStatus.NextCursor}, nil)
	staleText := ""
	if len(staleStatus.Content) > 0 {
		if text, ok := staleStatus.Content[0].(*mcp.TextContent); ok {
			staleText = text.Text
		}
	}
	if !staleStatus.IsError || !strings.Contains(staleText, "stale_cursor") {
		t.Fatalf("changed run status cursor = error=%t content=%q", staleStatus.IsError, staleText)
	}
	var current runStatus
	if result := call("story_tasks_status", map[string]any{"run_id": started.RunID}, &current); result.IsError {
		t.Fatalf("full-book status = %+v", result.StructuredContent)
	}
	if current.TotalTasks != planned.TaskCount || current.TaskSummariesComplete || current.NextCursor == "" || len(current.Tasks) != statusTaskLimit || current.TaskCounts.Completed != 1 || current.TaskCounts.Issued != 1 {
		t.Fatalf("full-book progress = %+v", current)
	}
	var remainder runStatus
	if result := call("story_tasks_status", map[string]any{"run_id": started.RunID, "cursor": current.NextCursor}, &remainder); result.IsError {
		t.Fatalf("second full-book status page = %+v", result.StructuredContent)
	}
	if !remainder.TaskSummariesComplete || remainder.NextCursor != "" || len(remainder.Tasks) != planned.TaskCount-statusTaskLimit {
		t.Fatalf("full-book status remainder = %+v", remainder)
	}
}

func TestSDKDiscoveryAndEscapedResponseLimit(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	ws, err := workspace.New(root, workspace.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := newServer(ws)
	const sizeTestTool = "test_escaped_response"
	addTool(server, sizeTestTool, "Test the response limit", true, func(context.Context, noArgs) (map[string]string, error) {
		// One representation fits. The escaped structured and text copies
		// together exceed the actual JSON-RPC frame limit.
		return map[string]string{"text": strings.Repeat("<", 300_000)}, nil
	})
	ctx := t.Context()
	for _, protocol := range []string{"2025-11-25", "2025-06-18"} {
		t.Run(protocol, func(t *testing.T) {
			ct, st := mcp.NewInMemoryTransports()
			ss, err := server.Connect(ctx, st, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ss.Close()
			client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			cs, err := client.Connect(ctx, ct, &mcp.ClientSessionOptions{ProtocolVersion: protocol})
			if err != nil {
				t.Fatal(err)
			}
			defer cs.Close()
			list, err := cs.ListTools(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(list.Tools) != 16 {
				t.Fatalf("tool count = %d", len(list.Tools))
			}
			toolNames := map[string]bool{}
			for _, tool := range list.Tools {
				toolNames[tool.Name] = true
				if (tool.Name == "story_tasks_next" || tool.Name == "story_tasks_submit" || tool.Name == "story_compile_start") && tool.Annotations.ReadOnlyHint {
					t.Fatalf("mutation advertised as read-only: %s", tool.Name)
				}
			}
			for _, name := range []string{"story_analysis_list", "story_analysis_show", "story_analysis_compare", "story_author_context_list", "story_author_context_history", "story_review_list", "story_review_show"} {
				if !toolNames[name] {
					t.Fatalf("new read tool is missing from discovery: %s", name)
				}
			}
			inspected, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "story_project_inspect", Arguments: map[string]any{}})
			if err != nil || inspected.IsError {
				t.Fatalf("inspect = %+v, %v", inspected, err)
			}
			if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("discovery or inspection created a project: %v", err)
			}
			result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: sizeTestTool, Arguments: map[string]any{}})
			if err != nil || !result.IsError {
				t.Fatalf("expected bounded tool error, got %+v, %v", result, err)
			}
			structured, err := json.Marshal(result.StructuredContent)
			if err != nil || !strings.Contains(string(structured), `"code":"response_limit"`) {
				t.Fatalf("structured error = %s, %v", structured, err)
			}
			if text, ok := result.Content[0].(*mcp.TextContent); !ok || !strings.Contains(text.Text, `"code":"response_limit"`) {
				t.Fatalf("text error = %+v", result.Content)
			}
		})
	}
}
