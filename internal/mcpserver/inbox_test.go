package mcpserver

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestInboxToolsRegisteredWithoutRawRequests(t *testing.T) {
	session, cleanup := connectTestSessionOptions(t, "test-token", http.NotFoundHandler(), Options{DisableRawRequest: true})
	defer cleanup()
	listed, err := session.ListTools(testContext(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if findTool(listed.Tools, "tripsy_raw_request") != nil {
		t.Fatal("raw requests should be disabled")
	}
	for _, action := range []string{"list", "show", "update", "delete"} {
		tool := findTool(listed.Tools, "tripsy_inbox_"+action)
		if tool == nil {
			t.Fatalf("missing inbox %s tool", action)
		}
		annotations := tool.Annotations
		if annotations == nil || annotations.ReadOnlyHint != (action == "list" || action == "show") || annotations.DestructiveHint == nil || *annotations.DestructiveHint != (action == "delete" || action == "update") || annotations.OpenWorldHint == nil || *annotations.OpenWorldHint != (action == "update") {
			t.Fatalf("incorrect annotations for %s: %#v", tool.Name, annotations)
		}
		if action == "update" && !annotations.IdempotentHint {
			t.Fatal("inbox update should be idempotent")
		}
	}
	schema := toolSchemaString(t, findTool(listed.Tools, "tripsy_inbox_update"))
	for _, field := range []string{"id", "subject", "trip_id", "activity_id", "hosting_id", "transportation_id"} {
		if !strings.Contains(schema, `"`+field+`"`) {
			t.Fatalf("update schema missing %s: %s", field, schema)
		}
	}
}

func TestInboxListCombinesPages(t *testing.T) {
	calls := 0
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || r.URL.Path != "/v1/automation/emails" || r.Header.Get("Authorization") != "Token test-token" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "2" {
			_, _ = w.Write([]byte(`{"count":2,"next":null,"results":[{"id":56,"subject":"Hotel confirmation","attachments_count":1}]}`))
		} else {
			_, _ = w.Write([]byte(`{"count":2,"next":"/v1/automation/emails?page=2","results":[{"id":55,"subject":"Bus confirmation","body_preview":"Your ticket","attachments_count":2}]}`))
		}
	}))
	defer cleanup()
	res := callTool(t, session, "tripsy_inbox_list", map[string]any{})
	if res.IsError || calls != 2 {
		t.Fatalf("calls=%d result=%s", calls, toolText(res))
	}
	data := structuredMap(t, res)["data"].(map[string]any)
	items := data["results"].([]any)
	if len(items) != 2 || data["next"] != nil || items[0].(map[string]any)["body_preview"] != "Your ticket" || items[1].(map[string]any)["subject"] != "Hotel confirmation" {
		t.Fatalf("invalid inbox results: %#v", data)
	}
}

func TestInboxShowPreservesFullDetailsAndEscapesID(t *testing.T) {
	const detail = `{"id":"a/b","subject":"Bus confirmation","body":"Full booking email","body_html":"<p>Full booking email</p>","attachments":[{"id":9,"filename":"ticket.pdf","file_type":"application/pdf","download_url":"https://example.com/ticket.pdf"}],"extra_metadata":{"reservation":"ABC123"}}`
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.EscapedPath() != "/v1/automation/emails/a%2Fb" || r.URL.RawQuery != "" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(detail))
	}))
	defer cleanup()
	res := callTool(t, session, "tripsy_inbox_show", map[string]any{"id": " a/b "})
	if res.IsError {
		t.Fatal(toolText(res))
	}
	var want any
	decoder := json.NewDecoder(strings.NewReader(detail))
	decoder.UseNumber()
	if err := decoder.Decode(&want); err != nil {
		t.Fatal(err)
	}
	if got := structuredMap(t, res)["data"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("email details changed: got %#v, want %#v", got, want)
	}
}

func TestInboxUpdateSupportedFields(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{})
	for _, payload := range []map[string]any{
		{"subject": "Renamed booking"},
		{"subject": ""},
		{"trip_id": "42"},
		{"activity_id": "101"},
		{"hosting_id": "202"},
		{"transportation_id": "303"},
		{"subject": "Renamed bus ticket", "transportation_id": "303"},
	} {
		name, _ := json.Marshal(payload)
		t.Run(string(name), func(t *testing.T) {
			calls := 0
			setHandler(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "PATCH" || r.URL.EscapedPath() != "/v1/automation/emails/a%2Fb" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				var got map[string]any
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if !reflect.DeepEqual(got, payload) {
					t.Errorf("payload = %#v, want %#v", got, payload)
				}
				w.WriteHeader(http.StatusOK)
			})
			args := map[string]any{"id": "a/b"}
			for key, value := range payload {
				args[key] = value
			}
			res := callTool(t, session, "tripsy_inbox_update", args)
			if res.IsError || calls != 1 {
				t.Fatalf("calls=%d result=%s", calls, toolText(res))
			}
			if got := structuredMap(t, res)["status_code"]; got != json.Number("200") {
				t.Fatalf("empty-body success status = %v", got)
			}
		})
	}
}

func TestInboxRejectsInvalidInputsWithoutAPIRequest(t *testing.T) {
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid input should not reach the API")
	}))
	defer cleanup()
	for _, action := range []string{"show", "update", "delete"} {
		res := callTool(t, session, "tripsy_inbox_"+action, map[string]any{"id": " "})
		if !res.IsError || !strings.Contains(toolText(res), "id is required") {
			t.Fatalf("invalid %s id: %s", action, toolText(res))
		}
	}
	if res := callTool(t, session, "tripsy_inbox_update", map[string]any{"id": "55"}); !res.IsError || !strings.Contains(toolText(res), "subject or one move target") {
		t.Fatalf("empty update: %s", toolText(res))
	}
	fields := []string{"trip_id", "activity_id", "hosting_id", "transportation_id"}
	for i, field := range fields {
		res := callTool(t, session, "tripsy_inbox_update", map[string]any{"id": "55", field: " "})
		if !res.IsError || !strings.Contains(toolText(res), field+" must not be empty") {
			t.Fatalf("empty %s: %s", field, toolText(res))
		}
		for _, other := range fields[i+1:] {
			res := callTool(t, session, "tripsy_inbox_update", map[string]any{"id": "55", field: "42", other: "303"})
			if !res.IsError || !strings.Contains(toolText(res), "only one move target") {
				t.Fatalf("multiple targets %s and %s: %s", field, other, toolText(res))
			}
		}
	}
}

func TestInboxAPIErrors(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{})
	for _, tt := range []struct {
		action string
		status int
		args   map[string]any
	}{
		{"show", http.StatusNotFound, map[string]any{"id": "55"}},
		{"update", http.StatusForbidden, map[string]any{"id": "55", "transportation_id": "303"}},
	} {
		t.Run(tt.action, func(t *testing.T) {
			setHandler(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"detail":"Not allowed"}`))
			})
			if res := callTool(t, session, "tripsy_inbox_"+tt.action, tt.args); !res.IsError || toolText(res) != "Tripsy API returned HTTP "+strconv.Itoa(tt.status) {
				t.Fatalf("unexpected API error: %s", toolText(res))
			}
		})
	}
}

func TestInboxDelete(t *testing.T) {
	calls := 0
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "DELETE" || r.URL.EscapedPath() != "/v1/automation/emails/a%2Fb" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer cleanup()
	res := callTool(t, session, "tripsy_inbox_delete", map[string]any{"id": "a/b"})
	if res.IsError || calls != 1 || structuredMap(t, res)["data"].(map[string]any)["success"] != true {
		t.Fatalf("calls=%d result=%s", calls, toolText(res))
	}
}
