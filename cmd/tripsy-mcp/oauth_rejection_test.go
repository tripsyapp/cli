package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/tripsyapp/cli/v2/internal/mcpserver"
)

func TestMCPRequiresCompleteOAuthRejection(t *testing.T) {
	const limit = 1 << 20
	body := strings.Repeat("x", 2*limit)
	gzipBody := func(data string) string {
		t.Helper()
		var buf bytes.Buffer
		writer := gzip.NewWriter(&buf)
		if _, err := io.WriteString(writer, data); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	atLimit := gzipBody(body[:limit])
	overLimit := gzipBody(body)

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		for _, tc := range []struct {
			name, body                 string
			dropped, gzipped, fallback bool
		}{
			{name: "empty", fallback: true},
			{name: "at limit", body: body[:limit], fallback: true},
			{name: "gzip at limit", body: atLimit, gzipped: true, fallback: true},
			{name: "dropped at limit", body: body[:limit], dropped: true},
			{name: "above limit", body: body[:limit+1]},
			{name: "dropped above limit", body: body, dropped: true},
			{name: "missing gzip trailer", body: overLimit[:len(overLimit)-1], gzipped: true},
		} {
			t.Run(fmt.Sprintf("%d/%s", status, tc.name), func(t *testing.T) {
				var fallback atomic.Int32
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/v1/me" {
						fallback.Add(1)
						io.WriteString(w, `{"id":42}`)
						return
					}
					if tc.dropped {
						w.Header().Set("Content-Length", fmt.Sprint(len(tc.body)+1))
					}
					if tc.gzipped {
						w.Header().Set("Content-Encoding", "gzip")
					}
					w.WriteHeader(status)
					io.WriteString(w, tc.body)
				}))
				defer upstream.Close()
				verify := mcpserver.HostedTokenVerifier(upstream.URL, upstream.URL+"/userinfo")
				handler := requireMCPBearerToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusNoContent)
				}), verify, &auth.RequireBearerTokenOptions{})
				req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
				req.Header.Set("Authorization", "Bearer example")
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if tc.fallback {
					if rec.Code != http.StatusNoContent || fallback.Load() != 1 {
						t.Fatalf("HTTP %d, fallback calls=%d", rec.Code, fallback.Load())
					}
				} else if rec.Code != http.StatusInternalServerError || strings.TrimSpace(rec.Body.String()) != "token verification failed" || fallback.Load() != 0 {
					t.Fatalf("expected generic failure without fallback, got HTTP %d, fallback calls=%d", rec.Code, fallback.Load())
				}
			})
		}
	}
}
