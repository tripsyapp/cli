package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/tripsyapp/cli/v2/internal/mcpserver"
)

func TestCanceledAfterVerification(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	const private = "private cancellation detail"
	verify := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		if token == "abandoned" {
			cancel(errors.New(private))
		}
		return &auth.TokenInfo{UserID: "42", Expiration: time.Now().Add(time.Minute)}, nil
	}
	calls := 0
	handler := requireMCPBearerToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if info := auth.TokenInfoFromContext(r.Context()); info == nil || info.UserID != "42" {
			t.Fatal("missing identity")
		}
		w.WriteHeader(http.StatusNoContent)
	}), verify, nil)
	for _, tt := range []struct {
		ctx    context.Context
		token  string
		status int
	}{
		{ctx, "abandoned", http.StatusRequestTimeout},
		{t.Context(), "live", http.StatusNoContent},
	} {
		req := httptest.NewRequestWithContext(tt.ctx, http.MethodPost, "/mcp", nil)
		req.Header.Set("Authorization", "Bearer "+tt.token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tt.status || w.Body.Len() != 0 || w.Header().Get("WWW-Authenticate") != "" {
			t.Errorf("unexpected status %d, body or challenge for %s", w.Code, tt.token)
		}
	}
	if calls != 1 {
		t.Errorf("dispatched %d requests, want only the live one", calls)
	}
}

// Model a buffered 450 KiB upload whose request is canceled just as the
// verifier returns a valid identity. Include the stateless SDK's body reads.
func BenchmarkCanceledBeforeMCPDispatch(b *testing.B) {
	var checks atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/me" {
			b.Error("unexpected API request")
		}
		checks.Add(1)
		io.WriteString(w, `{"id":42}`)
	}))
	defer provider.Close()
	server, info, err := mcpserver.New(mcpserver.Options{APIBase: provider.URL, ConfigDir: b.TempDir(), RequestTokenOnly: true, DisableRawRequest: true})
	if err != nil {
		b.Fatal(err)
	}
	handler := requireMCPBearerToken(newMCPHTTPHandler(server, true, false, nil), mcpserver.BearerTokenVerifier(info.APIBase), nil)
	body := `{"jsonrpc":"2.0","method":"tools/call","id":1,"params":{"name":"tripsy_documents_upload","arguments":{"trip_id":"42","filename":"invoice.pdf","content_type":"application/pdf","content_base64":"` + strings.Repeat("A", 600<<10) + `"}}}`
	var read int64
	for b.Loop() {
		ctx, cancel := context.WithCancel(b.Context())
		// Cancel once the verifier has read the full response from the local
		// HTTP/1.1 server, before control returns to the MCP handler.
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{PutIdleConn: func(err error) {
			if err == nil {
				cancel()
			}
		}})
		payload := strings.NewReader(body)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1/mcp", payload)
		req.Header.Set("Authorization", "Bearer test")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		handler.ServeHTTP(httptest.NewRecorder(), req)
		if ctx.Err() == nil {
			b.Error("missed cancellation")
		}
		cancel()
		read += int64(len(body) - payload.Len())
	}
	if checks.Load() != int64(b.N) {
		b.Fatal("expected one token check per request")
	}
	b.ReportMetric(float64(read)/float64(b.N), "body_bytes/op")
}
