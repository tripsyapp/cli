package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDiscoverySchemaReuse(t *testing.T) {
	original := &mcp.Tool{Name: "test", InputSchema: map[string]any{"type": "object"}}
	current := original
	var nextCursor string
	var calls int
	handler := cacheDiscoverySchemas(func(context.Context, string, mcp.Request) (mcp.Result, error) {
		calls++
		return &mcp.ListToolsResult{Tools: []*mcp.Tool{current}, NextCursor: nextCursor, Cacheable: mcp.Cacheable{TTLMs: calls}}, nil
	})
	list := func(cursor string) *mcp.Tool {
		t.Helper()
		before := calls
		result, err := handler(t.Context(), "tools/list", &mcp.ListToolsRequest{Params: &mcp.ListToolsParams{Cursor: cursor}})
		if err != nil {
			t.Fatal(err)
		}
		page := result.(*mcp.ListToolsResult)
		if calls != before+1 || page.TTLMs != calls || page.NextCursor != nextCursor {
			t.Fatal("reused request-specific fields")
		}
		return page.Tools[0]
	}

	first := list("")
	if _, ok := first.InputSchema.(json.RawMessage); !ok || first == original || first.OutputSchema != nil || list("") != first {
		t.Fatal("expected a separate reusable discovery copy")
	}
	if _, ok := original.InputSchema.(map[string]any); !ok {
		t.Fatal("registered schema was modified")
	}
	if list("another-page") != original {
		t.Fatal("reused a tool on a cursor request")
	}
	nextCursor = "next"
	if list("") != original {
		t.Fatal("reused a tool on a partial page")
	}
	nextCursor = ""
	current = &mcp.Tool{Name: "test", InputSchema: map[string]any{"type": "object", "description": "changed"}}
	if list("") != current {
		t.Fatal("reused a replaced tool")
	}
}
