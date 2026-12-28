package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Run with -benchtime=1x when measuring the paced link against the old reader.
func BenchmarkAttachmentPage(b *testing.B) {
	const prefix = `{"results":[{"id":42,"attachments":[{"payload":"`
	const suffix = `"}]}]}`
	block := strings.Repeat("A", 64<<10)
	for _, tc := range []struct {
		name  string
		size  int
		delay time.Duration
	}{
		{"512KiB", 512 << 10, 0},
		{"8MiB", 8 << 20, 0},
		{"65MiB", 65 << 20, 0},
		{"65MiB_paced", 65 << 20, time.Millisecond},
	} {
		b.Run(tc.name, func(b *testing.B) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(prefix)+tc.size+len(suffix)))
				w.Header().Set("Content-Type", "application/json")
				w.(http.Flusher).Flush()
				io.WriteString(w, prefix)
				for i := 0; i < tc.size; i += len(block) {
					time.Sleep(tc.delay)
					if _, err := io.WriteString(w, block); err != nil {
						return
					}
				}
				io.WriteString(w, suffix)
			}))
			defer srv.Close()
			client := NewClient(srv.URL, "test")
			for b.Loop() {
				resp, err := client.RequestAllPages(b.Context(), http.MethodGet, "/v2/trip/42/emails", nil, nil)
				if tc.size > maxListBytes {
					if resp != nil || err == nil || !strings.Contains(err.Error(), "response size limit exceeded") {
						b.Fatalf("expected size error, got %v", err)
					}
				} else if err != nil || resp == nil {
					b.Fatalf("expected a complete page, got %v", err)
				}
			}
		})
	}
}
