package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/output"
)

func TestEmailListPages(t *testing.T) {
	for cmd, path := range map[string]string{"emails": "/v1/emails", "inbox": "/v1/automation/emails"} {
		t.Run(cmd, func(t *testing.T) {
			a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != path {
					t.Errorf("unexpected path %s", r.URL)
				}
				if r.URL.Query().Get("page") == "2" {
					w.Write([]byte(`{"results":[{"id":2}]}`))
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"count": 2, "results": []any{map[string]int{"id": 1}}, "next": path + "?page=2"})
			})
			defer cleanup()
			a.args = []string{cmd, "list"}
			if err := a.execute(t.Context()); err != nil {
				t.Fatal(err)
			}
			var out struct {
				Data struct {
					Results []struct{ ID int }
					Next    *string
				}
				Summary string
			}
			if err := json.Unmarshal(a.stdout.(*bytes.Buffer).Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if len(out.Data.Results) != 2 || out.Data.Results[1].ID != 2 || out.Data.Next != nil || len(out.Summary) == 0 || out.Summary[0] != '2' {
				t.Fatal(a.stdout)
			}
		})
	}
}

func TestInboxListDetails(t *testing.T) {
	const path = "/v1/automation/emails"
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != path || r.Header.Get("Authorization") != "Token test-token" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		switch r.URL.RawQuery {
		case "":
			w.Write([]byte(`{"results":[{"id":56,"date":"2026-06-08","subject":"Flight","body_preview":"Gate A","attachments_count":2}],"next":"/v1/automation/emails?page=2"}`))
		case "page=2":
			w.Write([]byte(`{"results":[{"id":"57","subject":"Hôtel","body_preview":"Room ready","attachments_count":0}]}`))
		default:
			t.Errorf("unexpected query %s", r.URL.RawQuery)
		}
	})
	defer cleanup()
	a.out = output.Options{IsTerminal: true}
	a.args = []string{"inbox", "ls", "--details"}
	if err := a.execute(t.Context()); err != nil {
		t.Fatal(err)
	}
	const want = `Inbox email
  id: 56
  date: 2026-06-08
  subject: Flight
  body_preview: Gate A
  attachments_count: 2
Inbox email
  id: 57
  subject: Hôtel
  body_preview: Room ready
  attachments_count: 0
`
	if got := a.stdout.(*bytes.Buffer).String(); got != want {
		t.Errorf("details = %q, want %q", got, want)
	}
}

func TestInboxDetailsUntrustedFields(t *testing.T) {
	if got := formatInboxDetails(nil); got != "No inbox.\n" {
		t.Fatal(got)
	}
	got := formatInboxDetails([]any{
		map[string]any{"id": "9\t", "date": "2026\r", "subject": "\x1b[31mRed", "body_preview": "Line\n\u202e", "attachments_count": "3\a", "content": "private"},
		map[string]any{"id": json.Number("42"), "subject": map[string]any{"payload": "private"}, "body_preview": []any{"private"}, "attachments_count": nil},
	})
	const want = `Inbox email
  id: 9\t
  date: 2026\r
  subject: \x1b[31mRed
  body_preview: Line\n\u202e
  attachments_count: 3\a
Inbox email
  id: 42
`
	if got != want {
		t.Errorf("unsafe details %q", got)
	}
}

func TestInboxListDetailsOnlyAffectTerminal(t *testing.T) {
	for _, opts := range []output.Options{{}, {JSON: true, IsTerminal: true}, {Quiet: true, IsTerminal: true}, {IsTerminal: true}} {
		a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"results":[{"id":56,"body_preview":"Gate A","attachments_count":1}]}`))
		})
		defer cleanup()
		a.out = opts
		render := func(flag string) string {
			a.args = []string{"inbox", "list"}
			if flag != "" {
				a.args = append(a.args, flag)
			}
			a.stdout.(*bytes.Buffer).Reset()
			if err := a.execute(t.Context()); err != nil {
				t.Fatal(err)
			}
			return a.stdout.(*bytes.Buffer).String()
		}
		if opts.JSON || opts.Quiet || !opts.IsTerminal {
			if render("") != render("--details") {
				t.Errorf("changed JSON for %+v", opts)
			}
		} else if render("") != "Inbox\n  56  1\n" || render("") != render("--details=false") {
			t.Fatal("changed default table")
		}
	}
}
