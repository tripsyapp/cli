package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/output"
)

func TestBookingEmailTerminalList(t *testing.T) {
	const path = "/v2/trip/42/activity/5/emails"
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != path || r.Header.Get("Authorization") != "Token test-token" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		if r.URL.Query().Get("page") == "2" {
			io.WriteString(w, `{"results":[{"id":"2","date":"2026-06-06","subject":"Hôtel","attachments":[]}]}`)
			return
		}
		fmt.Fprintf(w, `{"next":"%s?page=2","results":[{"id":9007199254740993,"date":"2026-06-05","subject":"Flight\n\u001b[31m\u202e","content":"private","attachments":[{"payload":"private"},{"filename":"private"}]},{"id":{"nested":"private"},"date":["private"],"subject":{"payload":"private"},"attachments":"private"}]}`, path)
	})
	defer cleanup()
	a.out = output.Options{IsTerminal: true}
	a.args = []string{"booking-emails", "ls", "--trip", "42", "--parent", "activity:5"}
	if err := a.execute(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := a.stdout.(*bytes.Buffer).String()
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 5 || strings.Contains(got, "private") || !strings.Contains(lines[4], "show ID") || !strings.Contains(lines[4], "--json") {
		t.Fatalf("unexpected table %q", got)
	}
	for i, want := range []string{"ID Date Files Subject", `9007199254740993 2026-06-05 2 Flight\n\x1b[31m\u202e`, "- - - -", "2 2026-06-06 0 Hôtel"} {
		if row := strings.Join(strings.Fields(lines[i]), " "); row != want {
			t.Errorf("row %q, want %q", row, want)
		}
	}
}

func TestBookingEmailFullOutput(t *testing.T) {
	terminal := output.Options{IsTerminal: true}
	for _, tc := range []struct {
		name, cmd string
		out       output.Options
	}{
		{"pipe", "booking-emails list", output.Options{}},
		{"json", "booking-emails list", output.Options{IsTerminal: true, JSON: true}},
		{"quiet", "booking-emails list", output.Options{IsTerminal: true, Quiet: true}},
		{"show", "booking-emails show 1", terminal},
		{"documents", "documents list", output.Options{IsTerminal: true, JSON: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const page = `{"results":[{"id":9007199254740993,"content":"private","attachments":[{"payload":"full payload"}]}]}`
			a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, page)
			})
			a.out = tc.out
			a.args = append(strings.Fields(tc.cmd), "--trip", "42")
			if err := a.execute(t.Context()); err != nil {
				t.Fatal(err)
			}
			got := a.stdout.(*bytes.Buffer).Bytes()
			var original any
			dec := json.NewDecoder(strings.NewReader(page))
			dec.UseNumber()
			if err := dec.Decode(&original); err != nil {
				t.Fatal(err)
			}
			summary := "1 attached emails"
			switch tc.name {
			case "documents":
				summary = "1 attached documents"
			case "show":
				summary = "Attached email"
			}
			var want bytes.Buffer
			if err := output.Render(&want, tc.out, output.Result{Data: original, Summary: summary}); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want.Bytes()) {
				t.Errorf("expected original JSON, got %s", got)
			}
		})
	}
}

func TestBookingEmailEmptyList(t *testing.T) {
	if got := formatBookingEmails([]any{}); got != "No booking emails.\n" {
		t.Fatal(got)
	}
	if got := formatBookingEmails(nil); !strings.Contains(got, "Unexpected") {
		t.Fatal(got)
	}
}

// Compare terminal renderers after the same eight original emails have been
// fetched. Excludes CLI startup, API time and terminal emulator costs.
func BenchmarkBookingEmailTerminalList(b *testing.B) {
	var items []any
	payload := strings.Repeat("A", 4*((500*1024+2)/3))
	for i := 1; i <= 8; i++ {
		items = append(items, map[string]any{
			"id": json.Number(fmt.Sprint(i)), "date": "2026-06-08T12:00:00Z", "subject": fmt.Sprintf("Booking %d", i),
			"content": "Booking confirmed", "attachments": []any{map[string]any{"filename": "ticket.pdf", "mail_content_type": "application/pdf", "payload": payload}},
		})
	}
	for _, mode := range []string{"full", "table"} {
		b.Run(mode, func(b *testing.B) {
			result := output.Result{Data: map[string]any{"results": items, "count": len(items), "next": nil, "previous": nil}}
			if mode == "table" {
				result.FormatHuman = func() string { return formatBookingEmails(items) }
			}
			b.ReportAllocs()
			for b.Loop() {
				if err := output.Render(io.Discard, output.Options{IsTerminal: true}, result); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestBookingEmailTerminalBareArray(t *testing.T) {
	a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[{"id":9007199254740993,"subject":"Calendar","content":"private","attachments":[{"payload":"private"}]}]`)
	})
	a.out = output.Options{IsTerminal: true}
	a.args = []string{"booking-emails", "list", "--trip", "42"}
	if err := a.execute(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(strings.Fields(a.stdout.(*bytes.Buffer).String()), " ")
	if !strings.Contains(got, "9007199254740993 - 1 Calendar") || strings.Contains(got, "private") {
		t.Fatalf("unexpected table %q", got)
	}
}

func TestBookingEmailTerminalInvalidSecondPage(t *testing.T) {
	for name, page := range map[string]string{
		"duplicate":  `{"results":[{"private":true,"private":false}]}`,
		"trailing":   `{"results":[]} private`,
		"attachment": `{"results":[{"attachments":[{"payload":"private\x"}]}]}`,
		"dropped":    `{"results":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("page") != "2" {
					io.WriteString(w, `{"results":[{"id":1,"subject":"private"}],"next":"/v2/trip/42/emails?page=2"}`)
					return
				}
				if name == "dropped" {
					w.Header().Set("Content-Length", "500")
				}
				io.WriteString(w, page)
			})
			defer cleanup()
			a.out = output.Options{IsTerminal: true}
			a.args = []string{"booking-emails", "list", "--trip", "42"}
			err := a.execute(t.Context())
			if err == nil || a.stdout.(*bytes.Buffer).Len() != 0 {
				t.Fatal("expected failure without a partial table")
			}
			if msg := userFacingError(err); msg != "could not read the booking email list" && msg != "unexpected EOF" {
				t.Errorf("unexpected decoder message %q", msg)
			}
		})
	}
}
