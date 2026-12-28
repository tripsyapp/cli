package api

import (
	"encoding/json"
	"testing"
)

func TestTripIndex(t *testing.T) {
	for _, tc := range []struct{ rows, want string }{
		{`[]`, `{"count":0,"results":[]}`},
		{`[{"id":9007199254740993,"name":"Rome","guests":[{"email":"private"}]},{"id":"8","name":"Rome","owner":7}]`, `{"count":2,"results":[{"id":9007199254740993,"name":"Rome"},{"id":"8","name":"Rome"}]}`},
		{`[{"id":1},{"id":2,"name":null},{"id":3,"name":""}]`, `{"count":3,"results":[{"id":1,"name":null},{"id":2,"name":null},{"id":3,"name":""}]}`},
	} {
		data := parseBody("application/json", []byte(`{"private":"secret","results":`+tc.rows+`}`))
		index, err := TripIndex(data, false)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(index)
		if err != nil || string(got) != tc.want {
			t.Fatalf("got %s, err %v", got, err)
		}
	}
}

func TestTripIndexRejectsMalformedEntries(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"results":[null]}`,
		`{"results":[],"count":1}`,
		`{"results":[],"next":true}`,
		`{"results":[{"id":1,"name":"Rome"},{"id":" ","name":"Paris"}]}`,
		`{"results":[{"id":{"secret":1},"name":"Rome"}]}`,
		`{"results":[{"id":1.5,"name":"Rome"}]}`,
		`{"results":[{"id":1,"name":{"private":"secret"}}]}`,
	} {
		if index, err := TripIndex(parseBody("application/json", []byte(body)), false); err == nil || index != nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestTripIndexDateFields(t *testing.T) {
	data := parseBody("application/json", []byte(`{"results":[{"id":1,"name":null,"timezone":null,"has_dates":true,"starts_at":null,"ends_at":null,"private":"secret"},{"id":2,"name":"Later","has_dates":false,"timezone":"Europe/Rome","starts_at":{"private":true},"ends_at":"placeholder"}]}`))
	for includeDates, want := range map[bool]string{
		false: `{"count":2,"results":[{"id":1,"name":null},{"id":2,"name":"Later"}]}`,
		true:  `{"count":2,"results":[{"ends_at":null,"has_dates":true,"id":1,"name":null,"starts_at":null,"timezone":null},{"has_dates":false,"id":2,"name":"Later","timezone":"Europe/Rome"}]}`,
	} {
		index, err := TripIndex(data, includeDates)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(index)
		if err != nil || string(got) != want {
			t.Errorf("includeDates=%t got %s, err=%v", includeDates, got, err)
		}
	}
}

func TestTripIndexRejectsInvalidDateFields(t *testing.T) {
	for _, key := range []string{"name", "has_dates", "timezone", "starts_at", "ends_at"} {
		for _, bad := range []any{nil, map[string]any{"extra": true}, []any{}, json.Number("42")} {
			row := map[string]any{"id": "7", "name": "Rome", "has_dates": true, "timezone": "Europe/Rome", "starts_at": "2026-01-01", "ends_at": "2026-01-03"}
			if bad == nil {
				delete(row, key)
			} else {
				row[key] = bad
			}
			if got, err := TripIndex(map[string]any{"results": []any{row}}, true); err == nil || got != nil {
				t.Errorf("accepted invalid %s in %v", key, row)
			}
		}
	}
}
