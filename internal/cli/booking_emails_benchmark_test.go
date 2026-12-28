package cli

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/output"
)

// Include the HTTP request, page decoder and terminal formatter. The same
// response bytes cross the local connection in both versions.
func BenchmarkBookingEmailTerminalRead(b *testing.B) {
	payload := base64.StdEncoding.EncodeToString(make([]byte, 500<<10))
	for _, count := range []int{1, 3, 8, 20} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			rows := make([]string, count)
			for i := range rows {
				rows[i] = fmt.Sprintf(`{"id":%d,"subject":"Flight confirmation %d","date":"2026-05-07","content":"%s","body_preview":"Confirmed","attachments":[{"filename":"ticket.pdf","payload":"%s"}]}`, i+1, i+1, strings.Repeat("Booking. ", 2000), payload)
			}
			page := []byte(`{"results":[` + strings.Join(rows, ",") + `],"next":null}`)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Write(page)
			}))
			defer upstream.Close()
			var out bytes.Buffer
			a := app{client: api.NewClient(upstream.URL, "test"), stdout: &out, out: output.Options{IsTerminal: true}, args: []string{"booking-emails", "list", "--trip", "42"}}
			for b.Loop() {
				out.Reset()
				if err := a.execute(b.Context()); err != nil {
					b.Fatal(err)
				}
				if bytes.Count(out.Bytes(), []byte("Flight confirmation")) != count {
					b.Fatal("missing booking")
				}
			}
			b.ReportMetric(float64(out.Len()), "terminal-B/op")
			b.ReportMetric(float64(len(page)), "api-B/op")
		})
	}
}
