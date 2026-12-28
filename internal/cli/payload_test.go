package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/config"
)

func TestParseValueRequiresCompleteJSON(t *testing.T) {
	for _, test := range []struct {
		value string
		want  any
	}{
		{value: "123 Main Street", want: "123 Main Street"},
		{value: "00123", want: "00123"},
		{value: "true story", want: "true story"},
		{value: "null island", want: "null island"},
		{value: "1 2", want: "1 2"},
		{value: `{"id":1} trailing`, want: `{"id":1} trailing`},
		{value: "  text  ", want: "text"},
		{value: "2026-06-03T09:00:00Z", want: "2026-06-03T09:00:00Z"},
		{value: "123", want: json.Number("123")},
		{value: "9007199254740993", want: json.Number("9007199254740993")},
		{value: " true ", want: true},
		{value: "null"},
		{value: `"00123"`, want: "00123"},
		{value: `[1,false]`, want: []any{json.Number("1"), false}},
		{value: `{"id":1}`, want: map[string]any{"id": json.Number("1")}},
	} {
		t.Run(test.value, func(t *testing.T) {
			if got := parseValue(test.value); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("parseValue() = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestAuthTokenRejectsInvalidArgumentsWithoutRevealingToken(t *testing.T) {
	t.Setenv("TRIPSY_AUTH_BACKEND", "file")
	for _, args := range [][]string{
		{"delete"}, {"sett"}, {"--unexpected"}, {"set", "first", "second"}, {"set", "first", "--token=second"}, {"set", "--token", "first", "--token=second"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			command := append([]string{"--token", "test-secret", "--config-dir", t.TempDir(), "auth", "token"}, args...)
			if code := Run(command, nil, &stdout, &stderr); code != 2 {
				t.Fatalf("code = %d, want usage error", code)
			}
			if stdout.Len() != 0 || strings.Contains(stderr.String(), "test-secret") {
				t.Fatal("invalid token arguments must not reveal the configured token")
			}
		})
	}
}

func TestPayloadFieldTypes(t *testing.T) {
	fs, err := parseFlags([]string{"--provider-reservation-code", "1234", "--transport-number", "12", "--departure-gate", "7", "--arrival-terminal", "3", "--data", `{"id":9007199254740993}`})
	if err != nil {
		t.Fatal(err)
	}
	got, err := buildPayload(fs, transportationFields)
	if err != nil || got["provider_reservation_code"] != "1234" || got["transport_number"] != "12" || got["departure_gate"] != "7" || got["arrival_terminal"] != "3" || got["id"] != json.Number("9007199254740993") {
		t.Fatal(got, err)
	}
	if err := decodePayload("{} {}", &got); err == nil {
		t.Fatal("expected trailing data error")
	}
	fs, err = parseFlags([]string{"--strict", "--nme", "Sample"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildPayload(fs, activityFields); err == nil {
		t.Error("expected unsupported flag error")
	}
}

func TestRawRequestJSONBody(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"string", []string{"--data", `"quoted"`}, `"quoted"`},
		{"null", []string{"--data", "null"}, "null"},
		{"override", []string{"--data", `{"id":9007199254740993,"name":"before"}`, "--set", "name=after"}, `{"id":9007199254740993,"name":"after"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != tc.want || r.URL.Query().Get("page") != "2" {
					t.Errorf("request %s body %q, error %v", r.URL, body, err)
				}
				w.WriteHeader(http.StatusNoContent)
			})
			args := append([]string{"PATCH", "/v1/me", "--query", "page=2"}, tc.args...)
			if err := a.rawRequest(t.Context(), args); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWriteRejectsDroppedInputsBeforeHTTP(t *testing.T) {
	a, closeServer := testAPIApp(t, func(http.ResponseWriter, *http.Request) {
		t.Error("invalid inputs reached the API")
	})
	defer closeServer()
	for _, args := range [][]string{
		{"transportations", "create", "--trip", "42", "--name", "Flight", "--gate", "4"},
		{"transportations", "update", "7", "--trip", "42", "--name", "Flight", "--terminal", "3"},
		{"trips", "create", "--name", "Rome", "--timezne", "Europe/Rome"},
		{"request", "PATCH", "/v1/me", "--data", "null", "--set", "name=Pat"},
		{"request", "PATCH", "/v1/me", "--data", "[]", "--set", "name=Pat"},
		{"request", "PATCH", "/v1/me", "--data", "{}", "--sett", "name=Pat"},
		{"request", "PATCH", "/v1/me", "--data", ""},
	} {
		a.args = args
		if err := a.execute(t.Context()); !errors.As(err, &usageErr{}) {
			t.Errorf("%v returned %v, want usage error", args, err)
		}
	}
}

func TestPasswordBytes(t *testing.T) {
	t.Setenv("TRIPSY_AUTH_BACKEND", "file")
	t.Setenv("TRIPSY_PASSWORD", " env ")
	for _, tc := range []struct {
		name string
		args []string
		want map[string]string
	}{
		{"login flag", []string{"login", "test", "--password", " flag "}, map[string]string{"password": " flag "}},
		{"environment", []string{"login", "test"}, map[string]string{"password": " env "}},
		{"confirmation", []string{"change-password", "--new-password", " new ", "--confirm-password", " new "}, map[string]string{"new_password1": " new ", "new_password2": " new "}},
		{"default confirmation", []string{"change-password", "--password", " new "}, map[string]string{"new_password1": " new ", "new_password2": " new "}},
		{"explicit empty confirmation", []string{"change-password", "--new-password", " new ", "--confirm="}, map[string]string{"new_password1": " new ", "new_password2": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
				var fields map[string]string
				if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
					t.Error(err)
				}
				for key, want := range tc.want {
					if got, ok := fields[key]; !ok || got != want {
						t.Errorf("%s missing or changed", key)
					}
				}
				io.WriteString(w, `{"token":"example"}`)
			})
			a.store = config.NewStore(t.TempDir())
			if err := a.auth(t.Context(), tc.args); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAuthTokenSetFlag(t *testing.T) {
	t.Setenv("TRIPSY_AUTH_BACKEND", "file")
	t.Setenv("TRIPSY_API_BASE", "")
	t.Setenv("TRIPSY_TOKEN", "ambient")
	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{[]string{"--token", "example"}, "example"},
		{[]string{"--token=example"}, "example"},
		{[]string{"--token=-example"}, "-example"},
	} {
		dir := t.TempDir()
		var out bytes.Buffer
		args := append([]string{"--config-dir", dir, "auth", "token", "set"}, tc.flags...)
		if code := Run(args, nil, &out, &out); code != 0 || strings.Contains(out.String(), "example") {
			t.Fatal("token set failed or revealed the token")
		}
		creds, err := config.NewStore(dir).LoadForAPI("", api.DefaultBaseURL, false)
		if err != nil || creds.Token != tc.want {
			t.Fatal("explicit token was not saved")
		}
	}
}

func TestInvalidTokenSetPreservesCredential(t *testing.T) {
	t.Setenv("TRIPSY_AUTH_BACKEND", "file")
	t.Setenv("TRIPSY_API_BASE", "")
	t.Setenv("TRIPSY_TOKEN", "")
	for _, flags := range [][]string{{"--token", "--help"}, {"--token", "--json"}, {"--token", "-v"}, {"--token=  "}, {"  "}} {
		t.Run(strings.Join(flags, " "), func(t *testing.T) {
			dir := t.TempDir()
			store := config.NewStore(dir)
			if err := store.SaveCredentials(config.Credentials{Token: "previous"}); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"--config-dir", dir, "auth", "token", "set"}, flags...)
			var out bytes.Buffer
			code := Run(args, nil, &out, &out)
			creds, err := store.LoadForAPI("", api.DefaultBaseURL, false)
			if code != 2 || err != nil || creds.Token != "previous" || strings.Contains(out.String(), "previous") {
				t.Errorf("invalid token set: exit %d, existing credential preserved: %t", code, creds.Token == "previous")
			}
		})
	}
}
