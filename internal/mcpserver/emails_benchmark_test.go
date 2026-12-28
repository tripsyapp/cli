package mcpserver

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/config"
)

// Model a hosted list request with three confirmations, each with a 500 KiB
// PDF. Both modes fetch the same full page. The two links are uncompressed.
func BenchmarkBookingEmailList(b *testing.B) {
	benchmarkBookingEmails(b, 3, []string{"full", "summary"})
}

func BenchmarkEightBookingEmailSummaries(b *testing.B) {
	benchmarkBookingEmails(b, 8, []string{"summary"})
}

func benchmarkBookingEmails(b *testing.B, count int, modes []string) {
	var emails []any
	for i := range count {
		emails = append(emails, map[string]any{
			"id": i + 1, "subject": fmt.Sprintf("Booking %d", i+1), "date": "2026-05-07T12:34:00Z",
			"body_preview": "Booking confirmed", "content": strings.Repeat("<p>Booking confirmed</p>", 800),
			"attachments": []any{map[string]any{
				"filename": "Ticket.pdf", "mail_content_type": "application/pdf",
				"payload": base64.StdEncoding.EncodeToString(make([]byte, 500<<10)),
			}},
		})
	}
	page, err := json.Marshal(map[string]any{"count": len(emails), "results": emails})
	if err != nil {
		b.Fatal(err)
	}
	args := map[string]string{"full": `{"trip_id":"42"}`, "summary": `{"trip_id":"42","summary_only":true}`}
	selected := map[string]string{}
	for _, name := range modes {
		selected[name] = args[name]
	}
	benchmarkEmailResponse(b, page, "tripsy_emails_list", fmt.Sprintf("Booking %d", count), 6_250_000, selected)
}

// One 1 MiB PDF and the original body over a 25 Mbit/s client link.
func BenchmarkBookingEmailBody(b *testing.B) {
	email, err := json.Marshal(map[string]any{
		"id": 100, "subject": "Flight itinerary",
		"content": strings.Repeat("<div class=\"content\">Check-in instructions for your trip. See the attached file for reservation details.</div>", 180),
		"attachments": []any{map[string]any{
			"filename": "Flight itinerary.pdf", "mail_content_type": "application/pdf",
			"payload": base64.StdEncoding.EncodeToString(make([]byte, 1<<20)),
		}},
	})
	if err != nil {
		b.Fatal(err)
	}
	benchmarkEmailResponse(b, email, "tripsy_emails_show", "Check-in instructions", 3_125_000, map[string]string{
		"full": `{"trip_id":"42","id":"100"}`,
		"body": `{"trip_id":"42","id":"100","omit_attachment_payloads":true}`,
	})
}

func benchmarkEmailResponse(b *testing.B, page []byte, tool, marker string, bytesPerSecond int64, modes map[string]string) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 5 ms plus transfer at 1 Gbit/s to the MCP server.
		time.Sleep(5*time.Millisecond + time.Duration(len(page))*time.Second/125_000_000)
		w.Header().Set("Content-Type", "application/json")
		w.Write(page)
	}))
	defer backend.Close()
	server := NewWithClientOptions(api.NewClient(backend.URL, "test-token"), config.NewStore(b.TempDir()), Options{DisableRawRequest: true})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
	for name, args := range modes {
		b.Run(name, func(b *testing.B) {
			body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `}}`
			var size int
			for b.Loop() {
				req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json, text/event-stream")
				res := httptest.NewRecorder()
				handler.ServeHTTP(res, req)
				if res.Code != http.StatusOK || !bytes.Contains(res.Body.Bytes(), []byte(marker)) {
					b.Fatal("missing booking")
				}
				size = res.Body.Len()
				// 25 ms plus transfer to the client.
				time.Sleep(25*time.Millisecond + time.Duration(size)*time.Second/time.Duration(bytesPerSecond))
			}
			b.ReportMetric(float64(size), "response-B/op")
		})
	}
}
