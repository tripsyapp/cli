package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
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
