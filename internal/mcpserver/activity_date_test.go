package mcpserver

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestActivitiesStartingOn(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	listed, err := session.ListTools(testContext(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if strings.Contains(toolSchemaString(t, tool), `"starts_on"`) != (tool.Name == "tripsy_activities_list") {
			t.Fatalf("unexpected schema for %s", tool.Name)
		}
	}
	const path = "/v2/trip/42/activities/"
	const fields = "activity_type,all_day,ends_at,id,name,starts_at,timezone"
	setHandler(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != path || r.Header.Get("Authorization") != "Token test-token" || q.Get("fields") != fields || q.Get("activityType") != "tour" || q.Has("starts_on") {
			t.Errorf("unexpected request %s", r.URL)
		}
		if q.Get("page") == "2" {
			io.WriteString(w, `{"results":[{"id":4,"name":"Tour","activity_type":"tour","all_day":false,"starts_at":"2025-01-06T16:00:00.123456+00:00","ends_at":"2025-01-06T17:00:00.456Z","timezone":"Asia/Tokyo","notes":"private-upstream-detail"}]}`)
			return
		}
		io.WriteString(w, `{"count":4,"next":"`+path+`?page=2&activityType=tour&fields=`+fields+`","results":[
            {"id":1,"name":"All day","starts_at":"2025-01-08T05:00:00Z","ends_at":"2025-01-09T05:00:00Z","timezone":"Pacific/Honolulu","all_day":true,"activity_type":"tour","notes":"private-upstream-detail"},
            {"id":2,"starts_at":"2025-01-06T10:00:00Z","ends_at":"2025-01-07T13:00:00Z","timezone":"UTC"},
            {"id":3,"starts_at":null,"timezone":null}
        ]}`)
	})
	res := callTool(t, session, "tripsy_activities_list", map[string]any{"trip_id": "42", "starts_on": "2025-01-07", "activity_type": "tour"})
	if res.IsError {
		t.Fatal(toolText(res))
	}
	assertNoInternalDetails(t, res)
	var want map[string]any
	decoder := json.NewDecoder(strings.NewReader(`{"count":2,"results":[
        {"id":1,"name":"All day","starts_at":"2025-01-08T05:00:00Z","ends_at":"2025-01-09T05:00:00Z","timezone":"Pacific/Honolulu","all_day":true,"activity_type":"tour"},
        {"id":4,"name":"Tour","activity_type":"tour","all_day":false,"starts_at":"2025-01-06T16:00:00.123456+00:00","ends_at":"2025-01-06T17:00:00.456Z","timezone":"Asia/Tokyo"}]}`))
	decoder.UseNumber()
	if err := decoder.Decode(&want); err != nil {
		t.Fatal(err)
	}
	if got := structuredMap(t, res)["data"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
}

func TestActivityDateDST(t *testing.T) {
	for stamp, date := range map[string]string{
		"2026-03-08T04:30:00Z": "2026-03-07",
		"2026-03-09T04:30:00Z": "2026-03-09",
		"2026-11-01T05:30:00Z": "2026-11-01",
		"2026-11-01T06:30:00Z": "2026-11-01",
		"2026-11-02T04:30:00Z": "2026-11-01",
	} {
		item := map[string]any{"id": "1", "starts_at": stamp, "timezone": "America/New_York", "all_day": false, "activity_type": "general"}
		data := map[string]any{"results": []any{item}}
		if got, err := activitiesForDate(data, date); err != nil || got["count"] != 1 {
			t.Errorf("failed to match %s on %s", stamp, date)
		}
		if got, err := activitiesForDate(data, "2026-09-01"); err != nil || got["count"] != 0 {
			t.Error("expected empty results")
		}
	}
}

func TestActivityDateInvalidInputs(t *testing.T) {
	session, _ := connectTableSession(t, Options{DisableRawRequest: true})
	for _, args := range []map[string]any{
		{"trip_id": ""},
		{"starts_on": ""},
		{"starts_on": nil},
		{"starts_on": "0000-01-01"},
		{"starts_on": "2026-02-29"},
		{"starts_on": "2026-03-04T00:00:00Z"},
		{"fields": []string{"name"}},
		{"fields_exclude": []string{"timezone"}},
		{"deleted": true},
		{"updated_since": "2026-01-01"},
		{"transportation_type": "train"},
	} {
		if _, ok := args["starts_on"]; !ok {
			args["starts_on"] = "2026-01-01"
		}
		if _, ok := args["trip_id"]; !ok {
			args["trip_id"] = "42"
		}
		if res := callTool(t, session, "tripsy_activities_list", args); !res.IsError {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestActivityDateFailsWithoutPartialResults(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	for name, body := range map[string]string{
		"missing results":   `{}`,
		"malformed results": `{"results":{}}`,
		"incomplete":        `{"count":2,"results":[]}`,
		"missing start":     `{"results":[{"id":1}]}`,
		"missing zone":      `{"results":[{"starts_at":"2026-01-03T00:00:00Z"}]}`,
		"server zone":       `{"results":[{"starts_at":"2026-01-03T00:00:00Z","timezone":"Local"}]}`,
		"invalid zone":      `{"results":[{"starts_at":"2026-01-03T00:00:00Z","timezone":"private-upstream-detail"}]}`,
		"invalid end":       `{"results":[{"starts_at":"2026-01-01T00:00:00Z","timezone":"UTC","ends_at":"invalid"}]}`,
		"invalid offset":    `{"results":[{"starts_at":"2026-01-03T00:00:00+24:00","timezone":"UTC"}]}`,
		"bad metadata":      `{"results":[{"starts_at":"2026-01-01T01:00:00Z","timezone":"UTC","name":{"notes":"private-upstream-detail"}}]}`,
		"second page":       `{"results":[{"id":1,"starts_at":"2026-01-01T01:00:00Z","timezone":"UTC","all_day":false,"activity_type":"tour","name":"private-upstream-detail"}],"next":"/v2/trip/42/activities/?page=2"}`,
	} {
		t.Run(name, func(t *testing.T) {
			setHandler(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("page") == "2" {
					io.WriteString(w, `{"results":[{"starts_at":"bad","timezone":"UTC"}]}`)
					return
				}
				io.WriteString(w, body)
			})
			res := callTool(t, session, "tripsy_activities_list", map[string]any{"trip_id": "42", "starts_on": "2026-01-01"})
			assertNoInternalDetails(t, res)
			if !res.IsError || res.StructuredContent != nil || !strings.Contains(toolText(res), "Retry without starts_on") {
				t.Errorf("unexpected result: %s", toolText(res))
			}
		})
	}
}
