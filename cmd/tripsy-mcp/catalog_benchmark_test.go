package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/mcpserver"
)

// Model preparing the same tools for a follow-up turn, including the client's
// cost of encoding the full catalog. The initial fetch is outside the timer.
func BenchmarkRepeatToolCatalog(b *testing.B) {
	for _, delay := range []time.Duration{0, 40 * time.Millisecond, 200 * time.Millisecond} {
		b.Run(delay.String(), func(b *testing.B) {
			server, info, err := mcpserver.New(mcpserver.Options{RequestTokenOnly: true, ConfigDir: b.TempDir(), DisableRawRequest: true})
			if err != nil {
				b.Fatal(err)
			}
			handler := requireMCPBearerToken(newMCPHTTPHandler(server, true, false, nil), mcpserver.BearerTokenVerifier(info.APIBase), nil)
			var requests atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				time.Sleep(delay)
				handler.ServeHTTP(w, r)
			}))
			defer srv.Close()
			client := mcp.NewClient(&mcp.Implementation{Name: "benchmark", Version: "0"}, nil)
			session, err := client.Connect(b.Context(), &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp"}, nil)
			if err != nil {
				b.Fatal(err)
			}
			defer session.Close()
			catalog := func() []byte {
				result, err := session.ListTools(b.Context(), nil)
				if err != nil {
					b.Fatal(err)
				}
				data, err := json.Marshal(result.Tools)
				if err != nil {
					b.Fatal(err)
				}
				return data
			}
			start := time.Now()
			first := catalog()
			initial := time.Since(start)
			if !bytes.Contains(first, []byte("tripsy_trips_list")) || requests.Load() < 2 {
				b.Fatal("missing initial tool catalog")
			}
			requests.Store(0)
			for b.Loop() {
				if !bytes.Equal(first, catalog()) {
					b.Fatal("changed catalog")
				}
			}
			b.ReportMetric(float64(requests.Load())/float64(b.N), "requests/op")
			b.ReportMetric(float64(initial.Nanoseconds())/1e6, "ms/first")
			b.ReportMetric(float64(len(first)), "catalog_bytes")
		})
	}
}
