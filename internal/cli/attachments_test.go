package cli

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/output"
)

func TestAttachmentReads(t *testing.T) {
	for _, tt := range []struct {
		cmd  string
		args []string
		path string
	}{
		{"documents", []string{"list"}, "/v2/trip/42/documents"},
		{"documents", []string{"show", "5", "--parent", "hosting:1"}, "/v2/trip/42/hosting/1/documents/5"},
		{"booking-emails", []string{"list", "--parent", "activity:8"}, "/v2/trip/42/activity/8/emails"},
		{"booking-emails", []string{"show", "9", "--parent", "transportation:7"}, "/v2/trip/42/transportation/7/emails/9"},
	} {
		t.Run(tt.path, func(t *testing.T) {
			a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != tt.path {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				w.Write([]byte(`{"results":[]}`))
			})
			defer cleanup()
			a.args = append(append([]string{tt.cmd}, tt.args...), "--trip", "42")
			if err := a.execute(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAttachmentParentMismatch(t *testing.T) {
	fs, err := parseFlags([]string{"--parent", "trip:5"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := parentFromFlags(fs, "42"); err == nil {
		t.Fatal("conflicting parent accepted")
	}
}

func TestAttachmentUpdatedSince(t *testing.T) {
	for _, cmd := range []string{"booking-emails", "documents"} {
		a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("updatedSince") != "2026-06-07T12:30:00+05:30" {
				t.Errorf("unexpected query %s", r.URL.RawQuery)
			}
			w.Write([]byte(`{"results":[]}`))
		})
		for _, args := range [][]string{
			{"show", "7", "--updated-since", "2026-06-07T00:00:00Z"},
			{"list", "--updated-since="},
			{"list", "--updated-since=2026-06-07T00:00:00Z", "--updated-since=2026-06-08T00:00:00Z"},
			{"list", "--updated-since", "2026-02-30T12:30:00Z"},
			{"list", "--updated-since", "2026-06-07T12:30:00"},
			{"list", "--updated-since", "2026-06-07T12:30:00+24:00"},
		} {
			a.args = append([]string{cmd, args[0], "--trip", "12"}, args[1:]...)
			if err := a.execute(t.Context()); err == nil {
				t.Errorf("accepted invalid args %v", args)
			}
		}
		a.args = []string{cmd, "ls", "--trip", "12", "--parent", "activity:34", "--updated-since", "2026-06-07T12:30:00+05:30"}
		if err := a.execute(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// Model a repeat check when all eight 500 KiB attachments are older than
// the API's overlap window. Uncompressed 50 Mbps link, 25 ms per request.
func BenchmarkCheckBookingEmails(b *testing.B) {
	const since = "2026-06-07T00:00:00Z"
	payload := base64.StdEncoding.EncodeToString(make([]byte, 500<<10))
	var records []string
	for i := range 8 {
		records = append(records, fmt.Sprintf(`{"id":%d,"attachments":[{"payload":"%s"}]}`, i+1, payload))
	}
	pages := map[string]string{"": `{"results":[` + strings.Join(records, ",") + `]}`, since: `{"results":[]}`}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := pages[r.URL.Query().Get("updatedSince")]
		time.Sleep(25*time.Millisecond + time.Duration(len(body))*time.Second/6250000)
		io.WriteString(w, body)
	}))
	defer server.Close()
	for _, cursor := range []string{"", since} {
		name := "full"
		args := []string{"list", "--trip", "42"}
		if cursor != "" {
			name = "recent"
			args = append(args, "--updated-since", cursor)
		}
		b.Run(name, func(b *testing.B) {
			a := app{client: api.NewClient(server.URL, "test"), stdout: io.Discard, out: output.Options{Quiet: true}}
			for b.Loop() {
				if err := a.attachmentRead(b.Context(), "emails", args); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(pages[cursor])), "response-B/op")
		})
	}
}
