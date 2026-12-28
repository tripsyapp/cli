package api

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
)

// For a complete object the verifier must see the same identity strings,
// numbers and claim presence as it did through the general API.
func FuzzIdentityMatchesProfile(f *testing.F) {
	for _, example := range []string{
		`{}`,
		`{"id":9007199254740993,"sub":" 0042 ","exp":2208988800,"email":"test"}`,
		`{"id":"123","sub":1.2,"exp":"2208988800"}`,
		`{"ID":42,"Sub":1,"EXP":1,"nested":{"id":1}}`,
		`{"id":42,"id":null,"sub":true,"exp":[]}`,
		`{"id":{},"sub":"x","exp":null}`,
		`{"\u0069d":-1,"s\u0075b":"\u0034\u0032","exp":1e12}`,
		`{"id":42}{"id":43}`,
		`{"sub":"42"} {`,
	} {
		f.Add([]byte(example))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		got, _ := parseIdentity("", raw).(map[string]any)
		profile, ok := parseBody("application/json", raw).(map[string]any)
		if !json.Valid(raw) || !ok {
			if len(got) != 0 {
				t.Fatal("unexpected claims outside one complete JSON object")
			}
			return
		}
		want := make(map[string]any)
		for _, key := range []string{"id", "sub", "exp"} {
			if value, present := profile[key]; present {
				// identityField ignores other types, but an invalid exp must remain present.
				switch value.(type) {
				case json.Number, string:
					want[key] = value
				default:
					want[key] = nil
				}
			}
		}
		if !maps.Equal(got, want) {
			t.Fatalf("identity fields = %#v, want %#v", got, want)
		}
	})
}

// Use a small budget to exercise the same decoded limit as RequestIdentity.
func TestIdentityGzipBudget(t *testing.T) {
	const body = `{"id":"42"}`
	for _, status := range []int{http.StatusOK, http.StatusPartialContent} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Encoding", "gzip")
				w.WriteHeader(status)
				g := gzip.NewWriter(w)
				io.WriteString(g, body)
				g.Close()
			}))
			defer srv.Close()
			c := NewClient(srv.URL, "")
			full, err := c.Request(t.Context(), http.MethodGet, "/v1/me", nil, nil)
			if err != nil || full == nil || full.StatusCode != status || full.Data == nil {
				t.Fatalf("general request lost response: %#v, %v", full, err)
			}
			for _, budget := range []int64{int64(len(body)), int64(len(body) - 1)} {
				remaining := budget
				resp, err := c.requestWithMode(t.Context(), http.MethodGet, "/v1/me", nil, nil, &remaining, identityResponse)
				if budget < int64(len(body)) {
					if err == nil || resp != nil {
						t.Fatal("accepted oversized decoded response")
					}
					continue
				}
				if err != nil || resp == nil || resp.StatusCode != status || remaining != 0 {
					t.Fatalf("response=%#v err=%v remaining=%d", resp, err, remaining)
				}
				if (resp.Data != nil) != (status == http.StatusOK) {
					t.Fatal("expected identity only on a complete HTTP 200 response")
				}
			}
		})
	}
}
