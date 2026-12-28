package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The SDK owns and validates the registered tools. For discovery only, keep
// copies with pre-encoded schemas. Never cache request metadata or results.
func cacheDiscoverySchemas(next mcp.MethodHandler) mcp.MethodHandler {
	var once sync.Once
	var registered, encoded []*mcp.Tool
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, req)
		list, ok := result.(*mcp.ListToolsResult)
		if err != nil || !ok || list == nil || list.NextCursor != "" {
			return result, err
		}
		if r, ok := req.(*mcp.ListToolsRequest); !ok || (r.Params != nil && r.Params.Cursor != "") {
			return result, nil
		}
		once.Do(func() {
			encoded = encodeToolSchemas(list.Tools)
			if encoded != nil {
				registered = slices.Clone(list.Tools)
			}
		})
		// AddTool requires immutable definitions. A replacement or a change
		// in ordering has different pointers and uses the SDK's original list.
		if encoded != nil && slices.Equal(registered, list.Tools) {
			list.Tools = slices.Clone(encoded)
		}
		return result, nil
	}
}

func encodeToolSchemas(tools []*mcp.Tool) []*mcp.Tool {
	copies := make([]*mcp.Tool, len(tools))
	for i, tool := range tools {
		clone := *tool
		for _, field := range []*any{&clone.InputSchema, &clone.OutputSchema} {
			if *field == nil {
				continue
			}
			data, err := json.Marshal(*field)
			if err != nil {
				return nil
			}
			*field = json.RawMessage(data)
		}
		copies[i] = &clone
	}
	return copies
}
