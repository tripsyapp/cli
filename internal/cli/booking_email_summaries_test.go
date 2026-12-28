package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/output"
)

func TestBookingEmailSummaryOutput(t *testing.T) {
	const path = "/v2/trip/42/activity/9/emails"
	for name, opts := range map[string]output.Options{
		"pipe":  {},
		"json":  {JSON: true, IsTerminal: true},
		"quiet": {Quiet: true, IsTerminal: true},
	} {
		t.Run(name, func(t *testing.T) {
			a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != path || r.URL.Query().Has("summary-only") || r.Header.Get("Authorization") != "Token test-token" {
					t.Errorf("unexpected request %s", r.URL)
				}
				if r.URL.Query().Get("page") == "2" {
					io.WriteString(w, `{"results":[{"id":"43","subject":null,"date":null,"attachments":[],"body_preview":{"subject":"private"}}]}`)
					return
				}
				io.WriteString(w, `{"subject":"private","next":"/v2/trip/42/activity/9/emails?page=2","results":[
					{"id":9007199254740993,"date":"2026-07-04T10:00:00Z","subject":"Hôtel","body_preview":"Hello",
					 "content":"private","activities":[{"id":"private"}],"attachments":[
						{"filename":"flight.pdf","mail_content_type":"application/pdf","payload":"private","id":"private"},
						{"filename":null,"mail_content_type":null}]}]}`)
			})
			defer cleanup()
			a.out = opts
			a.args = []string{"booking-emails", "ls", "--trip", "42", "--parent", "activity:9", "--summary-only"}
			if err := a.execute(t.Context()); err != nil {
				t.Fatal(err)
			}
			raw := a.stdout.(*bytes.Buffer).String()
			var got, want map[string]any
			if err := decodePayload(raw, &got); err != nil || strings.Contains(raw, "private") {
				t.Fatalf("unexpected output %s, err %v", raw, err)
			}
			if !opts.Quiet {
				if got["ok"] != true {
					t.Fatalf("expected envelope, got %s", raw)
				}
				got = objectMap(got["data"])
			}
			if err := decodePayload(`{"count":2,"results":[
				{"id":9007199254740993,"date":"2026-07-04T10:00:00Z","subject":"Hôtel","body_preview":"Hello",
				 "attachments":[{"filename":"flight.pdf","mail_content_type":"application/pdf"},{"filename":null,"mail_content_type":null}]},
				{"id":"43","subject":null,"date":null,"attachments":[]}]}`, &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("unexpected projection %s", raw)
			}
		})
	}
}

func TestBookingEmailSummaryInvalidOptions(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) { t.Error("invalid options made a request") })
	defer cleanup()
	for _, cmd := range []string{
		"documents list --trip 42 --summary-only",
		"booking-emails show 7 --trip 42 --summary-only",
		"booking-emails list --trip 42 --summary-only=false",
		"booking-emails list --trip 42 --summary-only=bad",
		"booking-emails list --trip 42 --summary-only --summary-only",
		"booking-emails list --trip --summary-only",
		"booking-emails list --trip 42 --summary-only",
	} {
		a.args = strings.Fields(cmd)
		a.out = output.Options{IsTerminal: cmd == "booking-emails list --trip 42 --summary-only"}
		if err := a.execute(t.Context()); err == nil || !strings.Contains(err.Error(), "--summary-only") {
			t.Errorf("%q returned %v", cmd, err)
		}
	}
}

func TestBookingEmailSummaryRejectsInvalidMetadata(t *testing.T) {
	for _, page := range []string{
		`{}`,
		`[{"id":{"id":"private"},"attachments":[]}]`,
		`[{"id":1,"attachments":[],"subject":["private"]}]`,
		`[{"id":2,"attachments":[{"filename":{"subject":"private"}}]}]`,
		`[{"id":2,"attachments":null}]`,
		`[{"id":2,"attachments":[{"payload":"private\x"}]}]`,
	} {
		a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, page) })
		a.args = []string{"booking-emails", "list", "--trip", "42", "--summary-only"}
		if err := a.execute(t.Context()); err == nil || strings.Contains(userFacingError(err), "private") || a.stdout.(*bytes.Buffer).Len() != 0 {
			t.Errorf("expected failure without data, got %v", err)
		}
	}
}

func TestBookingEmailSummaryEmptyArray(t *testing.T) {
	a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `[]`) })
	a.args = []string{"booking-emails", "list", "--trip", "42", "--summary-only"}
	a.out = output.Options{Quiet: true}
	if err := a.execute(t.Context()); err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, a.stdout.(*bytes.Buffer).Bytes()); err != nil || compact.String() != `{"count":0,"results":[]}` {
		t.Errorf("unexpected output %s %v", compact.String(), err)
	}
}
