package cli

import (
	"net/http"
	"testing"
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
