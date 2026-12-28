package mcpserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
)

func TestMCPResponsePrivacy(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{})
	raw := map[string]any{"method": "GET", "path": "/v1/me"}
	update := map[string]any{"id": "1", "subject": "Revised"}
	for _, tc := range []struct {
		name, tool  string
		args        map[string]any
		media, body string
	}{
		{"malformed", "tripsy_me_show", nil, "application/json", `{"name":"` + privateDetail},
		{"suffix", "tripsy_me_show", nil, "application/json", `{"name":"` + privateDetail + `"} invalid`},
		{"two objects", "tripsy_me_show", nil, "application/json", `{"name":"` + privateDetail + `"} {}`},
		{"html", "tripsy_me_show", nil, "text/html", "<html>" + privateDetail + "</html>"},
		{"plain", "tripsy_activities_list", map[string]any{"trip_id": "1"}, "text/plain", privateDetail},
		{"write", "tripsy_inbox_update", update, "text/html", privateDetail},
		{"raw json", "tripsy_raw_request", raw, "Application/JSON; charset=utf-8", privateDetail},
		{"raw vendor", "tripsy_raw_request", raw, "application/problem+json", privateDetail},
		{"raw html", "tripsy_raw_request", raw, "text/html", "<html>" + privateDetail + "</html>"},
		{"verbose status", "tripsy_status", map[string]any{"verbose": true}, "application/json", privateDetail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setHandler(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.media)
				io.WriteString(w, tc.body)
			})
			res := callTool(t, session, tc.tool, tc.args)
			assertNoInternalDetails(t, res)
			if tc.tool == "tripsy_status" {
				if res.IsError || structuredMap(t, res)["data"].(map[string]any)["api_check"] != "failed" {
					t.Error("expected failed API check")
				}
			} else if !res.IsError || toolText(res) != "Tripsy request failed" {
				t.Error("expected generic tool failure")
			}
		})
	}
}

func TestMCPValidResponses(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{})
	for _, tc := range []struct {
		name, tool  string
		args        map[string]any
		media, body string
		want        any
	}{
		{"empty write", "tripsy_inbox_update", map[string]any{"id": "1", "subject": "Revised"}, "text/html", "", nil},
		{"quoted", "tripsy_me_show", nil, "application/json", " \"hello\" \r\n", "hello"},
		{"raw vendor", "tripsy_raw_request", map[string]any{"method": "GET", "path": "/v1/me"}, "application/problem+json", `"hello"`, "hello"},
		{"mislabeled", "tripsy_me_show", nil, "text/plain", `true`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setHandler(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.media)
				io.WriteString(w, tc.body)
			})
			res := callTool(t, session, tc.tool, tc.args)
			if res.IsError || structuredMap(t, res)["data"] != tc.want {
				t.Error("unexpected success response")
			}
		})
	}
}

func TestMCPRemoteResponsePrivacy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, privateDetail)
	}))
	defer srv.Close()
	client := api.NewClient(srv.URL, "stored-token")
	NewWithClientOptions(client, nil, Options{})
	s := &service{client: client}
	req := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{TokenInfo: &auth.TokenInfo{Extra: map[string]any{
		tokenInfoTripsyTokenKey: "remote-token",
		tokenInfoAuthSchemeKey:  "Bearer",
	}}}}
	if _, err := s.request(t.Context(), req, http.MethodGet, "/v1/me", nil, nil); err == nil || publicToolError(err).Error() != "Tripsy request failed" {
		t.Error("expected generic failure for malformed remote response")
	}
	// A CLI sharing the original client can still read plain text.
	if resp, err := client.Request(t.Context(), http.MethodGet, "/v1/me", nil, nil); err != nil || resp.Data != privateDetail {
		t.Error("MCP changed the caller's API client")
	}
}
