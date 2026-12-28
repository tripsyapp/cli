package mcpserver

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestTravelStatusUpdateMe(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{})
	tools, err := session.ListTools(testContext(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	schema := toolSchemaString(t, findTool(tools.Tools, "tripsy_collaborators_update"))
	if !strings.Contains(schema, "is_travelling") || !strings.Contains(schema, "me to resolve") {
		t.Fatal("missing travel schema guidance")
	}
	for _, travelling := range []bool{false, true} {
		t.Run(map[bool]string{false: "following", true: "travelling"}[travelling], func(t *testing.T) {
			calls := 0
			setHandler(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("Content-Type", "application/json")
				if r.Method == "GET" && r.URL.Path == "/v1/me" {
					_, _ = w.Write([]byte(`{"id":7}`))
					return
				}
				if r.Method != "PATCH" || r.URL.Path != "/v1/trip/42/collaborator/7/permissions" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				var data map[string]any
				if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
					t.Error(err)
				}
				if len(data) != 1 || data["is_travelling"] != travelling {
					t.Errorf("unexpected permissions: %#v", data)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"user_id": 7, "permissions": data})
			})
			res := callTool(t, session, "tripsy_collaborators_update", map[string]any{"trip_id": "42", "user_id": "me", "permissions": map[string]any{"is_travelling": travelling}})
			if res.IsError || calls != 2 {
				t.Fatalf("calls=%d result=%s", calls, toolText(res))
			}
		})
	}
}

func TestGuestToolAuthenticationAndAPIErrors(t *testing.T) {
	for _, tt := range []struct {
		name, token, body string
		status            int
	}{
		{"unauthenticated", "", "", 0},
		{"missing identity", "test-token", `{}`, 200},
		{"identity forbidden", "test-token", `{"error":"Permission denied"}`, 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			session, cleanup := connectTestSession(t, tt.token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.token == "" || r.Method != "GET" || r.URL.Path != "/v1/me" {
					t.Error("unexpected request")
					return
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer cleanup()
			res := callTool(t, session, "tripsy_collaborators_update", map[string]any{"trip_id": "42", "user_id": "me", "permissions": map[string]any{"is_travelling": false}})
			if !res.IsError {
				t.Fatal("failed identity resolution must not report successful update")
			}
		})
	}
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"Permission denied"}`))
	}))
	defer cleanup()
	res := callTool(t, session, "tripsy_collaborators_delete", map[string]any{"trip_id": "42", "user_id": "7"})
	if !res.IsError || !strings.Contains(toolText(res), "403") {
		t.Fatalf("expected permission error, got %s", toolText(res))
	}
}

func TestDeletedTripsList(t *testing.T) {
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/trips/" || r.URL.Query().Get("deleted") != "true" {
			t.Errorf("unexpected request %s", r.URL)
		}
		w.Write([]byte(`{"count":2,"results":[{"id":1},{"id":2}]}`))
	}))
	defer cleanup()
	args := map[string]any{"deleted": true}
	res := callTool(t, session, "tripsy_trips_list", args)
	if res.IsError || len(structuredMap(t, res)["data"].(map[string]any)["results"].([]any)) != 2 {
		t.Fatalf("expected both IDs, got %s", toolText(res))
	}
	if callTool(t, session, "tripsy_trips_following_list", args).IsError {
		t.Fatal("expected unfiltered deleted IDs")
	}
}

func TestTripIndexWithoutRawRequests(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	setHandler(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v2/trips/" || r.Header.Get("Authorization") != "Token test-token" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if r.URL.Query().Get("page") == "2" {
			w.Write([]byte(`{"results":[{"id":"8","name":"Paris","owner":42}]}`))
			return
		}
		if q := r.URL.Query(); len(q) != 1 || q.Get("fields") != "id,name" {
			t.Errorf("unexpected query %s", r.URL)
		}
		w.Write([]byte(`{"private":"secret","results":[{"id":7,"name":"Rome","guests":[{"email":"private","permissions":{"is_travelling":false}}]}],"next":"/v2/trips/?page=2"}`))
	})
	res := callTool(t, session, "tripsy_trips_index", map[string]any{})
	if res.IsError {
		t.Fatal(toolText(res))
	}
	for _, v := range []any{structuredMap(t, res), json.RawMessage(toolText(res))} {
		wire, err := json.Marshal(v)
		if err != nil || strings.Contains(string(wire), "private") {
			t.Fatalf("unexpected result %s err=%v", wire, err)
		}
		var envelope struct{ Data map[string]any }
		if err := json.Unmarshal(wire, &envelope); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(envelope.Data)
		if err != nil || string(data) != `{"count":2,"results":[{"id":7,"name":"Rome"},{"id":"8","name":"Paris"}]}` {
			t.Fatalf("index=%s err=%v", data, err)
		}
	}
}

func TestTripIndexFailsOnBrokenPagination(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	for _, next := range []string{`"/v2/trips/?page=2"`, `"https://foreign.invalid/v2/trips/"`, `"/%zz"`, `{"bad":true}`} {
		setHandler(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("page") == "2" {
				w.Header().Set("Content-Length", "100")
				w.Write([]byte(`{"results":[`))
				return
			}
			w.Write([]byte(`{"results":[{"id":1,"name":"private"}],"next":` + next + `}`))
		})
		res := callTool(t, session, "tripsy_trips_index", map[string]any{})
		if !res.IsError || res.StructuredContent != nil || strings.Contains(toolText(res), "private") {
			t.Errorf("expected a failed call with no partial data, next=%s", next)
		}
	}
}

func TestTripIndexIncludeDates(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	setHandler(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/trips/" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if r.URL.Query().Get("page") == "2" {
			w.Write([]byte(`{"results":[{"id":8,"name":null,"has_dates":false,"starts_at":"private","ends_at":"private","timezone":null,"guests":[{"email":"private"}]}]}`))
			return
		}
		if q := r.URL.Query(); len(q) != 1 || q.Get("fields") != "id,name,has_dates,starts_at,ends_at,timezone" {
			t.Errorf("unexpected request %s", r.URL)
		}
		w.Write([]byte(`{"count":2,"results":[{"id":7,"name":"Rome","timezone":"Europe/Rome","has_dates":true,"starts_at":"2026-12-01","ends_at":null,"owner":"private"}],"next":"/v2/trips/?page=2"}`))
	})
	args := map[string]any{"include_dates": true}
	res := callTool(t, session, "tripsy_trips_index", args)
	if res.IsError {
		t.Fatal(toolText(res))
	}
	for _, v := range []any{structuredMap(t, res), json.RawMessage(toolText(res))} {
		wire, err := json.Marshal(v)
		if err != nil || strings.Contains(string(wire), "private") {
			t.Fatalf("unexpected result %s err=%v", wire, err)
		}
		var envelope struct{ Data map[string]any }
		if err := json.Unmarshal(wire, &envelope); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(envelope.Data)
		if err != nil || string(data) != `{"count":2,"results":[{"ends_at":null,"has_dates":true,"id":7,"name":"Rome","starts_at":"2026-12-01","timezone":"Europe/Rome"},{"has_dates":false,"id":8,"name":null,"timezone":null}]}` {
			t.Errorf("unexpected data %s err=%v", data, err)
		}
	}
	setHandler(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"results":[{"id":7,"name":"Trip","timezone":{"private":true},"has_dates":false}]}`))
	})
	res = callTool(t, session, "tripsy_trips_index", args)
	if !res.IsError || res.StructuredContent != nil || strings.Contains(toolText(res), "private") {
		t.Errorf("expected safe failure, got %s", toolText(res))
	}
}
