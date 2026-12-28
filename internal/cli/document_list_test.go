package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/output"
)

func TestDocumentTerminalList(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v2/trip/42/documents" || r.Header.Get("Authorization") != "Token test-token" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if r.URL.Query().Get("page") == "2" {
			io.WriteString(w, `{"results":[{"id":"3","file_type":"url","title":"Hôtel","temp_read_url":"private"}]}`)
			return
		}
		io.WriteString(w, `{"next":"/v2/trip/42/documents?page=2","results":[
 {"id":9007199254740993,"file_type":"application/pdf","title":"Pass\n\u001b[31m\u202e","temp_read_url":"private",
 "activities":[{"id":"10","notes":"private"},{"id":20}],"hostings":[{"id":42}],"transportations":[{"id":90,"provider_reservation_code":"private"}]},
 {"id":{"value":"private"},"file_type":["private"],"title":{"text":"private"},"activities":[{"id":"private"}]}
 ]}`)
	})
	defer cleanup()
	a.out = output.Options{IsTerminal: true}
	a.args = []string{"documents", "ls", "--trip", "42"}
	if err := a.execute(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := a.stdout.(*bytes.Buffer).String()
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 5 || strings.Contains(got, "private") || !strings.Contains(lines[4], "show ID") || !strings.Contains(lines[4], "--json") {
		t.Fatalf("unexpected terminal list %q", got)
	}
	for i, want := range []string{
		"ID Type Linked items Title",
		`9007199254740993 application/pdf activity:10, activity:20, hosting:42, transportation:90 Pass\n\x1b[31m\u202e`,
		"- - activity:- -", "3 url - Hôtel",
	} {
		if row := strings.Join(strings.Fields(lines[i]), " "); row != want {
			t.Errorf("row %q, want %q", row, want)
		}
	}
}

func TestDocumentTerminalChildScopes(t *testing.T) {
	for _, kind := range []string{"activity", "hosting", "transportation"} {
		t.Run(kind, func(t *testing.T) {
			a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v2/trip/42/"+kind+"/5/documents" {
					t.Errorf("unexpected request %s", r.URL)
				}
				io.WriteString(w, `{"results":[{"id":7,"url":"private","description":"private","file_type":"url\r\n","title":null}]}`)
			})
			a.out = output.Options{IsTerminal: true}
			a.args = []string{"documents", "list", "--trip", "42", "--parent", kind + ":5"}
			if err := a.execute(t.Context()); err != nil {
				t.Fatal(err)
			}
			got := a.stdout.(*bytes.Buffer).String()
			if !strings.Contains(got, kind+":5") || strings.Contains(got, "private") || !strings.Contains(got, `url\r\n`) {
				t.Fatalf("unexpected output %q", got)
			}
		})
	}
}

func TestDocumentListFullOutput(t *testing.T) {
	for _, tc := range []struct {
		cmd string
		out output.Options
	}{
		{"documents list", output.Options{}},
		{"documents list", output.Options{IsTerminal: true, JSON: true}},
		{"documents list", output.Options{IsTerminal: true, Quiet: true}},
		{"documents show 1", output.Options{IsTerminal: true}},
	} {
		a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
			doc := `{"id":1,"title":"Pass","url":"private"}`
			if strings.HasSuffix(r.URL.Path, "/1") {
				io.WriteString(w, doc)
				return
			}
			io.WriteString(w, `{"results":[`+doc+`]}`)
		})
		a.out = tc.out
		a.args = append(strings.Fields(tc.cmd), "--trip", "42")
		if err := a.execute(t.Context()); err != nil {
			t.Fatal(err)
		}
		got := a.stdout.(*bytes.Buffer).Bytes()
		if !json.Valid(got) || !bytes.Contains(got, []byte("private")) {
			t.Fatalf("%s: expected full JSON, got %s", tc.cmd, got)
		}
	}
}

func TestDocumentTerminalEmptyList(t *testing.T) {
	if got := formatDocumentList([]any{}, "trip", "42"); got != "No documents.\n" {
		t.Fatal(got)
	}
	if got := formatDocumentList(nil, "trip", "42"); !strings.Contains(got, "Unexpected") {
		t.Fatal(got)
	}
}

func TestDocumentTerminalIncompleteList(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			w.Header().Set("Content-Length", "32")
			io.WriteString(w, `{"results":[`)
			return
		}
		io.WriteString(w, `{"results":[{"id":1,"title":"Pass"}],"next":"/v2/trip/42/documents?page=2"}`)
	})
	defer cleanup()
	a.out = output.Options{IsTerminal: true}
	a.args = []string{"documents", "list", "--trip", "42"}
	if err := a.execute(t.Context()); err == nil || a.stdout.(*bytes.Buffer).Len() != 0 {
		t.Fatalf("expected an error without partial output, got err=%v stdout=%s", err, a.stdout)
	}
}
