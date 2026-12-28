package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/mcpserver"
)

func discoveryRequest(ctx context.Context, endpoint, version string) *http.Request {
	params := `{}`
	if version == "2026-07-28" {
		params = `{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}`
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":`+params+`}`))
	if err != nil {
		panic(err)
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Mcp-Protocol-Version", version)
	req.Header.Set("Mcp-Method", "tools/list")
	return req
}

func TestDiscoveryWireParity(t *testing.T) {
	for _, disableRaw := range []bool{false, true} {
		want := map[string][]byte{}
		for _, hosted := range []bool{false, true} {
			server := mcpserver.NewWithClientOptions(nil, nil, mcpserver.Options{DisableRawRequest: disableRaw, RequestTokenOnly: hosted})
			handler := newMCPHTTPHandler(server, true, false, nil)
			for _, version := range []string{"2025-11-25", "2026-07-28", "2025-11-25"} {
				ctx, cancel := context.WithCancel(t.Context())
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, discoveryRequest(ctx, "http://localhost/mcp", version))
				cancel()
				got := w.Body.Bytes()
				if w.Code != 200 || !bytes.Contains(got, []byte("tripsy_trips_list")) || bytes.Contains(got, []byte("tripsy_raw_request")) == disableRaw {
					t.Fatalf("%s missing or incorrect tool catalog (status %d)", version, w.Code)
				}
				if prev := want[version]; prev != nil && !bytes.Equal(prev, got) {
					t.Fatalf("%s discovery response changed (raw disabled=%t)", version, disableRaw)
				}
				want[version] = got
			}
		}
	}
}

// Send an actual POST for each discovery, as distinct clients do when first
// connecting to one running server. Includes loopback HTTP and reading the
// response. Excludes server startup and the client's schema parsing.
func BenchmarkHostedToolDiscovery(b *testing.B) {
	server := mcpserver.NewWithClientOptions(nil, nil, mcpserver.Options{DisableRawRequest: true, RequestTokenOnly: true})
	handler := newMCPHTTPHandler(server, true, false, nil)
	hosted := httptest.NewServer(requireMCPBearerToken(handler, mcpserver.BearerTokenVerifier("http://localhost"), nil))
	defer hosted.Close()
	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		b.Run(version, func(b *testing.B) {
			request := func() []byte {
				resp, err := hosted.Client().Do(discoveryRequest(b.Context(), hosted.URL+"/mcp", version))
				if err != nil {
					b.Fatal(err)
				}
				defer resp.Body.Close()
				data, err := io.ReadAll(resp.Body)
				if err != nil || resp.StatusCode != http.StatusOK {
					b.Fatalf("read catalog: HTTP %d, %v", resp.StatusCode, err)
				}
				return data
			}
			want := request()
			if !bytes.Contains(want, []byte("tripsy_trips_list")) {
				b.Fatal("missing tools")
			}
			for b.Loop() {
				if !bytes.Equal(request(), want) {
					b.Fatal("catalog changed")
				}
			}
			b.ReportMetric(float64(len(want)), "response-B/op")
		})
	}
}
