package api

import (
	"encoding/json"
	"maps"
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
