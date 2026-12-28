package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
)

const privateDetail = "private-upstream-detail"

func assertNoInternalDetails(t *testing.T, result *mcp.CallToolResult) {
	t.Helper()
	wire, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), privateDetail) {
		t.Error("internal detail present in MCP result")
	}
}

func TestToolErrorDisclosure(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{})
	setHandler(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, privateDetail, http.StatusServiceUnavailable)
	})
	for _, name := range []string{"tripsy_me_show", "tripsy_inbox_list", "tripsy_trips_list", "tripsy_status"} {
		t.Run(name, func(t *testing.T) {
			res := callTool(t, session, name, map[string]any{})
			assertNoInternalDetails(t, res)
			if name == "tripsy_status" {
				if res.IsError || structuredMap(t, res)["data"].(map[string]any)["api_check"] != "failed" {
					t.Error("expected failed API check")
				}
			} else if !res.IsError || toolText(res) != "Tripsy API returned HTTP 503" {
				t.Errorf("expected status-only error, got %q", toolText(res))
			}
		})
	}
	t.Run("pagination", func(t *testing.T) {
		setHandler(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"results":[],"next":"/more?cursor=`+privateDetail+`"}`)
		})
		res := callTool(t, session, "tripsy_inbox_list", map[string]any{})
		assertNoInternalDetails(t, res)
		if !res.IsError || toolText(res) != "Tripsy request failed" {
			t.Errorf("unexpected pagination error: %q", toolText(res))
		}
	})
}

func TestPublicToolErrorLimitGuidance(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{api.ErrResponseSizeLimit, "response size limit exceeded, request fewer fields or a shorter range"},
		{api.ErrPageLimit, "page limit exceeded, narrow the requested range"},
	} {
		for _, err := range []error{tc.err, fmt.Errorf("%s: %w", privateDetail, tc.err)} {
			if got := publicToolError(err).Error(); got != tc.want {
				t.Errorf("limit guidance = %q, want %q", got, tc.want)
			}
		}
		if got := publicToolError(errors.New(tc.want)).Error(); got != "Tripsy request failed" {
			t.Errorf("untrusted error with identical text was forwarded: %q", got)
		}
	}
}

type brokenOutput struct{}

func (brokenOutput) MarshalJSON() ([]byte, error) {
	return nil, errors.New(privateDetail)
}

func TestMCPOutputErrorDisclosure(t *testing.T) {
	server := NewWithClientOptions(nil, nil, Options{})
	addTool(server, "broken_output", "Broken Output", "Test response encoding", readOnly(), func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return nil, brokenOutput{}, nil
	})
	cs, cleanup := connectInMemory(t, server)
	defer cleanup()
	_, err := cs.CallTool(testContext(t), &mcp.CallToolParams{Name: "broken_output"})
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInternalError || rpcErr.Message != "Internal server error" || len(rpcErr.Data) > 0 {
		t.Fatalf("unexpected RPC error: %v", err)
	}

	_, err = cs.CallTool(testContext(t), &mcp.CallToolParams{Name: "unknown_tool"})
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("expected unknown tool error, got %v", err)
	}
}
