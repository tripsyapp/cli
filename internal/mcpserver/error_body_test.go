package mcpserver

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
)

func TestToolRequestsDiscardErrorBodies(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/drop" {
			w.Header().Set("Content-Length", "100")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"detail":"private"}`)
	}))
	defer server.Close()
	s := &service{client: api.NewClient(server.URL, "test")}
	remote := &mcp.CallToolRequest{
		Extra: &mcp.RequestExtra{
			TokenInfo: &auth.TokenInfo{Extra: map[string]any{tokenInfoTripsyTokenKey: "remote"}},
		},
	}
	for _, req := range []*mcp.CallToolRequest{nil, remote} {
		resp, err := s.request(t.Context(), req, http.MethodGet, "/v1/me", nil, nil)
		e, ok := err.(*api.Error)
		if !ok || e.StatusCode != http.StatusForbidden || e.Raw != nil || e.Data != nil ||
			resp == nil || resp.Data != nil || resp.StatusCode != http.StatusForbidden {
			t.Errorf("expected status-only error and response for remote=%v", req != nil)
		}
		if _, err := s.request(t.Context(), req, http.MethodGet, "/drop", nil, nil); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("expected truncation error, got %v", err)
		}
	}
	// Callers sharing the original client still receive complete diagnostics.
	_, err := s.client.Request(t.Context(), http.MethodGet, "/v1/me", nil, nil)
	if e, ok := err.(*api.Error); !ok || e.Data == nil || !strings.Contains(string(e.Raw), "private") {
		t.Fatal("original client lost response details")
	}
}

// Exercise the tool request and public error mapping over a local HTTP server.
func BenchmarkToolRead(b *testing.B) {
	for _, tc := range []struct {
		name, body string
		code       int
	}{
		{"ok", `{"id":123,"name":"Pat"}`, 200},
		{"auth", `{"detail":"Token expired"}`, 401},
		{"validation", `{"latitude":["A valid number is required."],"address":["This field is required."]}`, 422},
		{"gateway8", strings.Repeat("x", 8192), 503},
		{"gateway64", strings.Repeat("x", 65536), 503},
		{"gateway1024", strings.Repeat("x", 1<<20), 503},
		{"validation_many", `{"input":[` + strings.Repeat(`{"name":["This value is too long."]},`, 100) + `{}]}`, 400},
		{"slow", strings.Repeat("x", 65536), 503},
	} {
		b.Run(tc.name, func(b *testing.B) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.code != 503 {
					w.Header().Set("Content-Type", "application/json")
				}
				if tc.name == "slow" {
					time.Sleep(100 * time.Millisecond)
				}
				w.WriteHeader(tc.code)
				io.WriteString(w, tc.body)
			}))
			defer backend.Close()
			s := &service{client: api.NewClient(backend.URL, "test")}
			for b.Loop() {
				res, err := s.do(b.Context(), nil, "GET", "/v1/me", nil, nil, "Profile")
				if tc.code == 200 {
					if err != nil || res == nil {
						b.Fatal(err)
					}
				} else if err == nil || !strings.HasPrefix(publicToolError(err).Error(), "Tripsy API returned HTTP") {
					b.Fatal(err)
				}
			}
		})
	}
}
