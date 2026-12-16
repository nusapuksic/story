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
