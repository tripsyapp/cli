package mcpserver

import (
	"io"
	"net/http"
	"testing"
)

func TestIncompleteListErrorDisclosure(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{})
	for name, broken := range map[string]string{
		"object":          `{"results":[{"id":2}],"next":{"detail":"` + privateDetail + `"}}`,
		"number":          `{"results":[{"id":2}],"next":3}`,
		"boolean":         `{"results":[{"id":2}],"next":false}`,
		"array":           `{"results":[{"id":2}],"next":["` + privateDetail + `"]}`,
		"missing results": `{"next":"/more?token=` + privateDetail + `"}`,
		"invalid results": `{"results":{},"next":"/more?token=` + privateDetail + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, later := range []bool{false, true} {
				setHandler(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if later && r.URL.Query().Get("page") == "" {
						io.WriteString(w, `{"results":[{"id":1,"subject":"`+privateDetail+`"}],"next":"/more?page=2"}`)
						return
					}
					io.WriteString(w, broken)
				})
				res := callTool(t, session, "tripsy_inbox_list", nil)
				assertNoInternalDetails(t, res)
				if !res.IsError || res.StructuredContent != nil || toolText(res) != "Incomplete list. Retry the request." {
					t.Errorf("expected safe error without partial results, later page = %t", later)
				}
			}
		})
	}
}
