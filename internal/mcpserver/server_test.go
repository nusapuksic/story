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
	"github.com/nusapuksic/story/internal/workspace"
)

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
			if len(list.Tools) != 9 {
				t.Fatalf("tool count = %d", len(list.Tools))
			}
			for _, tool := range list.Tools {
				if (tool.Name == "story_tasks_next" || tool.Name == "story_tasks_submit" || tool.Name == "story_compile_start") && tool.Annotations.ReadOnlyHint {
					t.Fatalf("mutation advertised as read-only: %s", tool.Name)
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
