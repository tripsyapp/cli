package mcpserver

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestAttachmentUpdatedSince(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	tools, err := session.ListTools(testContext(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if strings.HasPrefix(tool.Name, "tripsy_documents_") || strings.HasPrefix(tool.Name, "tripsy_emails_") {
			if strings.Contains(toolSchemaString(t, tool), "updated_since") != strings.HasSuffix(tool.Name, "_list") {
				t.Errorf("unexpected updated_since schema on %s", tool.Name)
			}
		}
	}
	const since = "2026-06-07T12:30:00Z"
	for _, resource := range []string{"documents", "emails"} {
		name := "tripsy_" + resource + "_list"
		path := "/v2/trip/12/hosting/34/" + resource
		setHandler(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != path || r.URL.Query().Get("updatedSince") != since || r.Header.Get("Authorization") != "Token test-token" {
				t.Errorf("unexpected request %s", r.URL)
			}
			if r.URL.Query().Get("page") == "2" {
				fmt.Fprint(w, `{"results":[{"id":2}]}`)
				return
			}
			fmt.Fprintf(w, `{"results":[{"id":1,"content":"private"}],"next":"%s?updatedSince=%s&page=2"}`, path, since)
		})
		args := map[string]any{"trip_id": "12", "parent_type": "hosting", "parent_id": "34", "updated_since": since}
		if resource == "emails" {
			args["summary_only"] = true
		}
		res := callTool(t, session, name, args)
		if res.IsError || len(structuredMap(t, res)["data"].(map[string]any)["results"].([]any)) != 2 || (resource == "emails" && strings.Contains(toolText(res), "private")) {
			t.Fatal(toolText(res))
		}
		for _, v := range []string{"", "bad", "2026-06-07"} {
			args["updated_since"] = v
			if res := callTool(t, session, name, args); !res.IsError || !strings.Contains(toolText(res), "RFC3339") {
				t.Fatal(toolText(res))
			}
		}
	}
}
