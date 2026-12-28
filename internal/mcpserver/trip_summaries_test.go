package mcpserver

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestTripSummaries(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	setHandler(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/me" {
			w.Write([]byte(`{"id":7}`))
			return
		}
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/v2/trips/" || q.Has("summary_only") {
			t.Errorf("unexpected request %s", r.URL)
		}
		// Even if a pagination link loses its projection, guests and other
		// unexpected fields must be stripped from both output formats.
		if q.Get("page") == "2" {
			w.Write([]byte(`{"results":[
				{"id":"43","name":null,"timezone":null,"has_dates":false,"starts_at":"private","ends_at":"private",
				 "owner":8,"guests":[{"id":7,"permissions":{"is_travelling":true}}],"documents":[{"url":"private"}]},
				{"id":44,"name":"B","timezone":"UTC","has_dates":true,"starts_at":null,"ends_at":null,
				 "owner":7,"guests":[{"id":7,"permissions":{"is_travelling":false},"email":"private"}]}
			]}`))
			return
		}
		if q.Get("fields") != "ends_at,guests,has_dates,id,name,owner,starts_at,timezone" ||
			q.Get("updatedSince") != "2026-01-02T00:00:00Z" || len(q) != 2 {
			t.Errorf("unexpected projection %s", r.URL)
		}
		w.Write([]byte(`{"debug":"private","next":"/v2/trips/?page=2","results":[
			{"id":9007199254740993,"name":"A","timezone":"Europe/Rome","has_dates":true,
			 "starts_at":"2026-04-04","ends_at":"2026-04-07","owner":7,"guests":[]},
			{"id":42,"name":"A","timezone":"UTC","has_dates":false,"starts_at":"private","ends_at":"private",
			 "owner":8,"guests":[{"id":8},{"id":7,"permissions":{"is_travelling":false}}]}
		]}`))
	})
	for tool, want := range map[string]string{
		"tripsy_trips_list":           `{"count":2,"results":[{"ends_at":"2026-04-07","has_dates":true,"id":9007199254740993,"name":"A","starts_at":"2026-04-04","timezone":"Europe/Rome"},{"has_dates":false,"id":"43","name":null,"timezone":null}]}`,
		"tripsy_trips_following_list": `{"count":2,"results":[{"has_dates":false,"id":42,"name":"A","timezone":"UTC"},{"ends_at":null,"has_dates":true,"id":44,"name":"B","starts_at":null,"timezone":"UTC"}]}`,
	} {
		res := callTool(t, session, tool, map[string]any{"summary_only": true, "updated_since": "2026-01-02T00:00:00Z"})
		if res.IsError || strings.Contains(toolText(res), "private") {
			t.Fatalf("%s: %s", tool, toolText(res))
		}
		got, err := json.Marshal(structuredMap(t, res)["data"])
		if err != nil || string(got) != want {
			t.Errorf("%s: got %s, want %s, err %v", tool, got, want, err)
		}
	}
}

func TestTripSummaryOptions(t *testing.T) {
	session, _ := connectTableSession(t, Options{DisableRawRequest: true})
	tools, err := session.ListTools(testContext(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(toolSchemaString(t, findTool(tools.Tools, "tripsy_categories_list")), "summary_only") {
		t.Fatal("trip summary option leaked to categories")
	}
	for _, tool := range []string{"tripsy_trips_list", "tripsy_trips_following_list"} {
		if !strings.Contains(toolSchemaString(t, findTool(tools.Tools, tool)), "summary_only") {
			t.Errorf("%s missing summary_only", tool)
		}
		for key, value := range map[string]any{"deleted": true, "fields": []string{"id"}, "fields_exclude": []string{"timezone"}} {
			res := callTool(t, session, tool, map[string]any{"summary_only": true, key: value})
			if !res.IsError || !strings.Contains(toolText(res), key) {
				t.Errorf("%s accepted %s or returned unclear guidance: %s", tool, key, toolText(res))
			}
		}
	}
}

func TestTripSummaryInvalidResults(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{})
	for _, body := range []string{
		`{"error":"private"}`,
		`{"results":[{"owner":7,"guests":[],"id":{"name":"private"},"has_dates":false,"name":null,"timezone":null}]}`,
		`{"results":[{"owner":7,"guests":[],"id":42,"has_dates":"private","name":null,"timezone":null}]}`,
		`{"results":[{"owner":7,"guests":[],"id":42,"has_dates":false,"name":["private"],"timezone":null}]}`,
		`{"results":[{"owner":7,"guests":[],"id":42,"has_dates":true,"name":null,"timezone":null,"starts_at":null,"ends_at":{"private":true}}]}`,
		`{"results":[{"owner":7,"guests":[],"id":42,"has_dates":true,"name":null,"timezone":null}]}`,
	} {
		setHandler(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/me" {
				w.Write([]byte(`{"id":7}`))
				return
			}
			w.Write([]byte(body))
		})
		res := callTool(t, session, "tripsy_trips_list", map[string]any{"summary_only": true})
		if !res.IsError || res.StructuredContent != nil || toolText(res) != "Tripsy request failed" {
			t.Errorf("unexpected result %s", toolText(res))
		}
	}
}

func TestTripSummaryRequiresMembershipBeforeFiltering(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	for _, membership := range []string{
		``,
		`"owner":7,`,
		`"guests":[{"id":7,"permissions":{"is_travelling":true}}],`,
		`"owner":null,"guests":[],`,
		`"owner":8,"guests":null,`,
		`"owner":8,"guests":[{"id":8}],`,
		`"owner":7,"guests":[{}],`,
		`"owner":8,"guests":[{"id":" 7","permissions":{"is_travelling":true}}],`,
		`"owner":8,"guests":[{"id":7}],`,
		`"owner":8,"guests":[{"id":7,"permissions":{"is_travelling":"false"}}],`,
		`"owner":8,"guests":[{"id":7,"permissions":{"is_travelling":true}},{"id":7,"permissions":{"is_travelling":false}}],`,
	} {
		setHandler(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/me" {
				w.Write([]byte(`{"id":7}`))
				return
			}
			w.Write([]byte(`{"results":[
				{"id":1,"owner":7,"guests":[],"name":"valid","timezone":null,"has_dates":false},
				{` + membership + `"id":2,"name":"private","timezone":null,"has_dates":false}
			]}`))
		})
		for _, tool := range []string{"tripsy_trips_list", "tripsy_trips_following_list"} {
			res := callTool(t, session, tool, map[string]any{"summary_only": true})
			if !res.IsError || res.StructuredContent != nil || toolText(res) != "Tripsy request failed" {
				t.Errorf("%s accepted %q: %s", tool, membership, toolText(res))
			}
		}
	}
}
