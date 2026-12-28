package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestTravelStatusMovesTripBetweenLists(t *testing.T) {
	travelling := true
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/me":
			_, _ = w.Write([]byte(`{"id":7}`))
		case "PATCH /v1/trip/42/collaborator/7/permissions":
			var data map[string]any
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
				t.Error(err)
			}
			value, ok := data["is_travelling"].(bool)
			if !ok || len(data) != 1 {
				t.Errorf("expected only boolean travel flag, got %#v", data)
			}
			travelling = value
			_ = json.NewEncoder(w).Encode(map[string]any{"user_id": 7, "permissions": data})
		case "GET /v2/trips/":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{map[string]any{"id": 42, "name": "Shared trip", "owner": 8, "guests": []any{map[string]any{"id": 7, "permissions": map[string]any{"is_travelling": travelling}}}}}})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
	})
	defer cleanup()
	for _, tt := range []struct{ value, list, user string }{{"false", "following", "me"}, {"true", "list", "7"}} {
		if err := a.collaborators(context.Background(), []string{"update", tt.user, "--trip", "42", "--is-travelling", tt.value}); err != nil {
			t.Fatal(err)
		}
		a.stdout.(*bytes.Buffer).Reset()
		if err := a.trips(context.Background(), []string{tt.list}); err != nil {
			t.Fatal(err)
		}
		var envelope map[string]any
		if err := json.Unmarshal(a.stdout.(*bytes.Buffer).Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if len(results(envelope["data"])) != 1 {
			t.Fatalf("trip missing from %s list: %s", tt.list, a.stdout)
		}
	}
}

func TestCollaboratorUpdateMeDoesNotWriteWithoutIdentity(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/me" {
			t.Error("unexpected mutation")
		}
		_, _ = w.Write([]byte(`{}`))
	})
	defer cleanup()
	if err := a.collaborators(context.Background(), []string{"update", "me", "--trip", "42", "--is-travelling", "false"}); err == nil || !strings.Contains(err.Error(), "did not include id") {
		t.Fatalf("expected missing identity error, got %v", err)
	}
}

func TestDeletedTripIDs(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/trips/" || r.URL.Query().Get("deleted") != "true" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if r.URL.Query().Get("page") == "2" {
			w.Write([]byte(`{"results":[{"id":2}]}`))
			return
		}
		if r.URL.Query().Get("fields") != "id" {
			t.Error("expected id projection")
		}
		w.Write([]byte(`{"count":2,"results":[{"id":1}],"next":"/v2/trips/?deleted=true&page=2"}`))
	})
	defer cleanup()
	if err := a.trips(t.Context(), []string{"list", "--deleted", "--fields", "name"}); err != nil {
		t.Fatal(err)
	}
	var out struct{ Data struct{ Results []any } }
	if err := json.Unmarshal(a.stdout.(*bytes.Buffer).Bytes(), &out); err != nil || len(out.Data.Results) != 2 {
		t.Fatalf("expected both pages, got %s", a.stdout)
	}
	if err := a.trips(t.Context(), []string{"following", "--deleted"}); err != nil {
		t.Fatal(err)
	}
}

func TestTripsIndex(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v2/trips/" || r.Header.Get("Authorization") != "Token test-token" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if r.URL.Query().Get("page") == "2" {
			w.Write([]byte(`{"results":[{"id":2,"name":null,"owner":7}]}`))
			return
		}
		if q := r.URL.Query(); len(q) != 1 || q.Get("fields") != "id,name" {
			t.Errorf("unexpected query %s", r.URL)
		}
		w.Write([]byte(`{"results":[{"id":"1\n","name":"Rome\u001b[31m","guests":[{"id":7,"permissions":{"is_travelling":false}}]}],"next":"/v2/trips/?page=2"}`))
	})
	defer cleanup()
	for _, arg := range []string{"--deleted", "--fields", "7"} {
		if err := a.trips(t.Context(), []string{"index", arg}); err == nil {
			t.Errorf("accepted %s", arg)
		}
	}
	if err := a.trips(t.Context(), []string{"index"}); err != nil {
		t.Fatal(err)
	}
	buf := a.stdout.(*bytes.Buffer)
	var out struct{ Data map[string]any }
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(out.Data)
	if err != nil || string(got) != `{"count":2,"results":[{"id":"1\n","name":"Rome\u001b[31m"},{"id":2,"name":null}]}` {
		t.Fatalf("index=%s, err=%v", got, err)
	}
	a.out.JSON = false
	a.out.IsTerminal = true
	buf.Reset()
	if err := a.trips(t.Context(), []string{"index"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `1\n  Rome\x1b[31m`) || strings.ContainsAny(buf.String(), "\x1b\r") || strings.Count(buf.String(), "\n") != 3 {
		t.Errorf("terminal output %q", buf.String())
	}
}

func TestTripsIndexDates(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/trips/" || r.URL.Query().Get("fields") != "id,name,has_dates,starts_at,ends_at,timezone" || len(r.URL.Query()) != 1 {
			t.Errorf("unexpected request %s", r.URL)
		}
		w.Write([]byte(`{"results":[{"id":"4","name":"Rome","timezone":"Europe/Rome\u001b[2J","has_dates":true,"starts_at":"2027-01-01\n","ends_at":null},{"id":6,"name":"Paris","has_dates":false,"timezone":null,"starts_at":"hidden","ends_at":"hidden","guests":[{"id":7,"permissions":{"is_travelling":false}}]}]}`))
	})
	defer cleanup()
	for _, extra := range []string{"--dates", "--deleted", "--fields", "8"} {
		if err := a.trips(t.Context(), []string{"index", "--dates", extra}); err == nil {
			t.Errorf("accepted %q", extra)
		}
	}
	a.out.JSON = false
	a.out.IsTerminal = true
	if err := a.trips(t.Context(), []string{"index", "--dates"}); err != nil {
		t.Fatal(err)
	}
	want := "Trips (including followed trips)\n4  Rome  2027-01-01\\n to ?  Europe/Rome\\x1b[2J\n6  Paris  Undated\n"
	if got := a.stdout.(*bytes.Buffer).String(); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
