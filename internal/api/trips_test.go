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
		index, err := TripIndex(data)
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
		if index, err := TripIndex(parseBody("application/json", []byte(body))); err == nil || index != nil {
			t.Errorf("accepted %s", body)
		}
	}
}
