package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/output"
)

func TestCommandsJSON(t *testing.T) {
	t.Setenv("TRIPSY_AUTH_BACKEND", "file")
	var stdout, stderr bytes.Buffer
	code := Run([]string{"commands", "--json", "--config-dir", t.TempDir()}, nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}

	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope["ok"] != true {
		t.Fatalf("ok = %v, want true", envelope["ok"])
	}
	if _, ok := envelope["data"].([]any); !ok {
		t.Fatalf("data = %T, want []any", envelope["data"])
	}
	data, _ := json.Marshal(envelope["data"])
	text := string(data)
	for _, want := range []string{
		"cover_image_url",
		"https://images.unsplash.com/photo-",
		"activity-type tour",
		"categories create",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("command catalog missing %q in %s", want, text)
		}
	}
}

func TestRequestRequiresMethodAndPath(t *testing.T) {
	t.Setenv("TRIPSY_AUTH_BACKEND", "file")
	var stdout, stderr bytes.Buffer
	code := Run([]string{"request", "GET", "--config-dir", t.TempDir()}, nil, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
	if !bytes.Contains(stderr.Bytes(), []byte("request requires METHOD and PATH")) {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

func TestVersionDoesNotReadCredentials(t *testing.T) {
	t.Setenv("TRIPSY_AUTH_BACKEND", "file")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"--config-dir", dir, "--version"}, nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "tripsy version") {
		t.Fatalf("stdout = %q, want version output", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %s, want empty", stderr.String())
	}
}

func TestBuildPayloadRejectsNullDataObject(t *testing.T) {
	fs, err := parseFlags([]string{"--data", "null"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildPayload(fs, []string{"name"}); err == nil || !strings.Contains(err.Error(), "--data must be a JSON object") {
		t.Fatalf("buildPayload error = %v, want JSON object error", err)
	}
}

func TestRawRequestRejectsExternalURL(t *testing.T) {
	var called bool
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		called = true
		t.Errorf("API should not be called for an external request URL")
	})
	defer cleanup()

	err := a.rawRequest(context.Background(), []string{"GET", "https://example.com/v1/me"})
	if err == nil || !strings.Contains(err.Error(), "path must be a Tripsy API path") {
		t.Fatalf("rawRequest error = %v, want path validation error", err)
	}
	if called {
		t.Fatal("API was called, want validation failure before request")
	}
}

func TestFormatFullObjectShowsDocumentedAndExtraFields(t *testing.T) {
	got := formatFullObject("Activity", map[string]any{
		"id":            202,
		"name":          "Colosseum Tour",
		"activity_type": "sightseeing",
		"notes":         "Bring tickets",
		"address":       "Piazza del Colosseo",
		"latitude":      41.8902,
		"longitude":     12.4922,
		"period":        nil,
		"documents":     []any{},
		"custom_field":  "kept",
	}, activityDetailFields...)

	for _, want := range []string{
		"Activity",
		"id: 202",
		"name: Colosseum Tour",
		"activity_type: sightseeing",
		"notes: Bring tickets",
		"address: Piazza del Colosseo",
		"latitude: 41.8902",
		"longitude: 12.4922",
		"period: null",
		"documents:",
		"custom_field: kept",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("formatFullObject missing %q in:\n%s", want, got)
		}
	}
}

func TestTripsWriteCommandsUseV1(t *testing.T) {
	for _, tt := range []struct {
		name          string
		args          []string
		method        string
		path          string
		fieldsExclude string
	}{
		{name: "create", args: []string{"create", "--name", "Copenhagen"}, method: http.MethodPost, path: "/v1/trips", fieldsExclude: "documents,emails"},
		{name: "update", args: []string{"update", "42", "--name", "Copenhagen"}, method: http.MethodPatch, path: "/v1/trips/42", fieldsExclude: "documents,emails"},
		{name: "delete", args: []string{"delete", "42"}, method: http.MethodDelete, path: "/v1/trips/42", fieldsExclude: "documents,emails"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != tt.method {
					t.Errorf("method = %s, want %s", r.Method, tt.method)
				}
				if r.URL.Path != tt.path {
					t.Errorf("path = %s, want %s", r.URL.Path, tt.path)
				}
				if got := r.URL.Query().Get("fields!"); got != tt.fieldsExclude {
					t.Errorf("fields! = %q, want %q", got, tt.fieldsExclude)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":42,"name":"Copenhagen"}`))
			})

			if err := a.trips(context.Background(), tt.args); err != nil {
				t.Fatalf("trips(%v) failed: %v", tt.args, err)
			}
		})
	}
}

func TestTripsShowEscapesIDPathSegment(t *testing.T) {
	a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if got := r.RequestURI; !strings.HasPrefix(got, "/v1/trips/..%2Fme?") {
			t.Errorf("request URI = %q, want escaped trip id segment", got)
		}
		if got := r.URL.Query().Get("fields!"); got != "documents,emails" {
			t.Errorf("fields! = %q, want documents,emails", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"../me","name":"Escaped"}`))
	})

	if err := a.trips(context.Background(), []string{"show", "../me"}); err != nil {
		t.Fatalf("trips show failed: %v", err)
	}
}

func TestTripsListCombinesV2PaginatedResults(t *testing.T) {
	var paths []string
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if got := r.URL.Query().Get("fields!"); got != "" {
			t.Errorf("fields! = %q, want empty", got)
		}
		paths = append(paths, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.RequestURI() {
		case "/v1/me":
			_, _ = w.Write([]byte(`{"id":7}`))
		case "/v2/trips/?updatedSince=2026-05-01T00%3A00%3A00Z":
			_, _ = w.Write([]byte(`{"count":2,"next":"/v2/trips/?page=2","previous":null,"results":[{"id":1,"name":"One","owner":7,"guests":[{"id":7,"permissions":{"is_travelling":true}}]}]}`))
		case "/v2/trips/?page=2":
			_, _ = w.Write([]byte(`{"count":2,"next":null,"previous":"/v2/trips/","results":[{"id":2,"name":"Two","owner":7,"guests":[{"id":7,"permissions":{"is_travelling":true}}]}]}`))
		default:
			t.Errorf("unexpected request URI: %s", r.URL.RequestURI())
		}
	})
	defer cleanup()

	if err := a.trips(context.Background(), []string{"list", "--updated-since", "2026-05-01T00:00:00Z"}); err != nil {
		t.Fatalf("trips list failed: %v", err)
	}

	stdout := a.stdout.(*bytes.Buffer)
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	data := envelope["data"].(map[string]any)
	items := data["results"].([]any)
	if len(items) != 2 {
		t.Fatalf("results len = %d, want 2", len(items))
	}
	if data["next"] != nil {
		t.Fatalf("next = %v, want nil after aggregation", data["next"])
	}
	if got, want := strings.Join(paths, ","), "/v2/trips/?updatedSince=2026-05-01T00%3A00%3A00Z,/v2/trips/?page=2,/v1/me"; got != want {
		t.Fatalf("paths = %s, want %s", got, want)
	}
}

func TestTripsListFiltersTravellingTrips(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.RequestURI() {
		case "/v1/me":
			_, _ = w.Write([]byte(`{"id":7}`))
		case "/v2/trips/":
			_, _ = w.Write([]byte(`{"count":3,"next":null,"previous":null,"results":[{"id":1,"name":"Owner","owner":7,"guests":[{"id":7,"permissions":{"is_travelling":true}}]},{"id":2,"name":"Following","owner":8,"guests":[{"id":7,"permissions":{"is_travelling":false}}]},{"id":3,"name":"Travelling guest","owner":8,"guests":[{"id":7,"permissions":{"is_travelling":true}}]}]}`))
		default:
			t.Errorf("unexpected request URI: %s", r.URL.RequestURI())
		}
	})
	defer cleanup()

	if err := a.trips(context.Background(), []string{"list"}); err != nil {
		t.Fatalf("trips list failed: %v", err)
	}

	stdout := a.stdout.(*bytes.Buffer)
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	data := envelope["data"].(map[string]any)
	items := data["results"].([]any)
	if len(items) != 2 {
		t.Fatalf("results len = %d, want 2", len(items))
	}
	if objectMap(items[0])["id"] != float64(1) || objectMap(items[1])["id"] != float64(3) {
		t.Fatalf("expected trips 1 and 3, got %v", items)
	}
	if data["count"] != float64(2) {
		t.Fatalf("count = %v, want 2", data["count"])
	}
}

func TestTripsFollowingFiltersNonTravellingTrips(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.RequestURI() {
		case "/v1/me":
			_, _ = w.Write([]byte(`{"id":7}`))
		case "/v2/trips/":
			_, _ = w.Write([]byte(`{"count":2,"next":null,"previous":null,"results":[{"id":1,"name":"Following","owner":8,"guests":[{"id":7,"permissions":{"is_travelling":false}}]},{"id":2,"name":"Travelling","owner":8,"guests":[{"id":7,"permissions":{"is_travelling":true}}]}]}`))
		default:
			t.Errorf("unexpected request URI: %s", r.URL.RequestURI())
		}
	})
	defer cleanup()

	if err := a.trips(context.Background(), []string{"following"}); err != nil {
		t.Fatalf("trips following failed: %v", err)
	}

	stdout := a.stdout.(*bytes.Buffer)
	var envelope map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	data := envelope["data"].(map[string]any)
	items := data["results"].([]any)
	if len(items) != 1 {
		t.Fatalf("results len = %d, want 1", len(items))
	}
	if got := items[0].(map[string]any)["name"]; got != "Following" {
		t.Fatalf("name = %v, want Following", got)
	}
}

func TestDocumentAttachPathEscapesSegments(t *testing.T) {
	got := documentAttachPath("trip/42", "activity", "activity/9")
	want := "/v1/trip/trip%2F42/activity/activity%2F9/documents"
	if got != want {
		t.Fatalf("documentAttachPath = %q, want %q", got, want)
	}
}

func TestTripsCreateRejectsShortUnsplashPhotoID(t *testing.T) {
	var called bool
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		called = true
		t.Errorf("API should not be called with an invalid cover_image_url")
	})
	defer cleanup()

	err := a.trips(context.Background(), []string{
		"create",
		"--name", "Copenhagen",
		"--cover-image-url", "https://images.unsplash.com/photo-nWdsya5_Yms?ixlib=rb-4.1.0",
	})
	if err == nil {
		t.Fatal("trips create error = nil, want invalid cover_image_url error")
	}
	if !strings.Contains(err.Error(), "numeric Unsplash photo asset path") || !strings.Contains(err.Error(), "photo-nWdsya5_Yms") {
		t.Fatalf("error = %q, want specific Unsplash URL guidance", err.Error())
	}
	if called {
		t.Fatal("API was called, want validation failure before request")
	}
}

func TestTripSubresourceCommandsUseV2ForReadsAndV1ForWrites(t *testing.T) {
	// The resource handler is shared; cover each operation once. Creation is
	// covered for all three resources by the datetime flag tests below.
	for _, tt := range []struct {
		name          string
		spec          resourceSpec
		args          []string
		method        string
		path          string
		fieldsExclude string
	}{
		{name: "list activities", spec: activityResource, args: []string{"list", "--trip", "42", "--fields-exclude", "notes"}, method: http.MethodGet, path: "/v2/trip/42/activities/", fieldsExclude: "notes"},
		{name: "show hosting", spec: hostingResource, args: []string{"show", "--trip", "42", "9"}, method: http.MethodGet, path: "/v2/trip/42/hosting/9/"},
		{name: "update transportation", spec: transportationResource, args: []string{"update", "--trip", "42", "9", "--name", "Reservation"}, method: http.MethodPatch, path: "/v1/trip/42/transportation/9", fieldsExclude: "documents,emails"},
		{name: "delete activity", spec: activityResource, args: []string{"delete", "--trip", "42", "9"}, method: http.MethodDelete, path: "/v1/trip/42/activity/9", fieldsExclude: "documents,emails"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != tt.method {
					t.Errorf("method = %s, want %s", r.Method, tt.method)
				}
				if r.URL.Path != tt.path {
					t.Errorf("path = %s, want %s", r.URL.Path, tt.path)
				}
				if got := r.URL.Query().Get("fields!"); got != tt.fieldsExclude {
					t.Errorf("fields! = %q, want %q", got, tt.fieldsExclude)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":9,"name":"Reservation","results":[]}`))
			})

			if err := a.resource(context.Background(), tt.spec, tt.args); err != nil {
				t.Fatalf("%s(%v) failed: %v", tt.spec.Plural, tt.args, err)
			}
		})
	}
}

func TestCategoryCommandsUseV1Endpoints(t *testing.T) {
	for _, tt := range []struct {
		name         string
		args         []string
		method       string
		path         string
		queryDeleted string
		body         map[string]any
	}{
		{name: "list", args: []string{"list"}, method: http.MethodGet, path: "/v1/categories"},
		{name: "list deleted", args: []string{"list", "--deleted"}, method: http.MethodGet, path: "/v1/categories", queryDeleted: "true"},
		{name: "show", args: []string{"show", "12"}, method: http.MethodGet, path: "/v1/categories/12"},
		{name: "create", args: []string{"create", "--name", "Golf Clubs", "--slug", "golf-clubs", "--icon-name", "golf", "--color", "AABBCC"}, method: http.MethodPost, path: "/v1/categories", body: map[string]any{"name": "Golf Clubs", "slug": "golf-clubs", "icon_name": "golf", "color": "AABBCC"}},
		{name: "update", args: []string{"update", "12", "--color", "112233"}, method: http.MethodPatch, path: "/v1/categories/12", body: map[string]any{"color": "112233"}},
		{name: "replace", args: []string{"replace", "12", "--name", "Golf Clubs"}, method: http.MethodPut, path: "/v1/categories/12", body: map[string]any{"name": "Golf Clubs"}},
		{name: "delete", args: []string{"delete", "12"}, method: http.MethodDelete, path: "/v1/categories/12"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != tt.method {
					t.Errorf("method = %s, want %s", r.Method, tt.method)
				}
				if r.URL.Path != tt.path {
					t.Errorf("path = %s, want %s", r.URL.Path, tt.path)
				}
				if got := r.URL.Query().Get("deleted"); got != tt.queryDeleted {
					t.Errorf("deleted query = %q, want %q", got, tt.queryDeleted)
				}
				if tt.body != nil {
					var payload map[string]any
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Errorf("decode body: %v", err)
						return
					}
					for key, want := range tt.body {
						if payload[key] != want {
							t.Errorf("body[%s] = %v, want %v", key, payload[key], want)
						}
					}
				}
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodDelete {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				_, _ = w.Write([]byte(`{"id":12,"owner":1,"slug":"golf-clubs","icon_name":"golf","name":"Golf Clubs","color":"AABBCC","results":[{"id":12,"slug":"golf-clubs"}]}`))
			})

			if err := a.categories(context.Background(), tt.args); err != nil {
				t.Fatalf("categories(%v) failed: %v", tt.args, err)
			}
		})
	}
}

func TestTripSubresourceCreatePreservesDatetimeFlagValues(t *testing.T) {
	for _, tt := range []struct {
		name string
		spec resourceSpec
		path string
		args []string
		want map[string]any
	}{
		{
			name: "hosting",
			path: "/v1/trip/42/hostings",
			spec: hostingResource,
			args: []string{
				"create",
				"--trip", "42",
				"--name", "TEST",
				"--starts-at", "2026-12-01T10:00:00Z",
				"--ends-at", "2026-12-02T10:00:00Z",
				"--timezone", "Europe/Rome",
			},
			want: map[string]any{
				"name":      "TEST",
				"starts_at": "2026-12-01T10:00:00Z",
				"ends_at":   "2026-12-02T10:00:00Z",
				"timezone":  "Europe/Rome",
			},
		},
		{
			name: "activity",
			path: "/v1/trip/42/activities",
			spec: activityResource,
			args: []string{
				"create",
				"--trip", "42",
				"--name", "Tour",
				"--starts-at", "2026-12-01T10:00:00+02:00",
				"--ends-at", "2026-12-01T12:00:00+02:00",
				"--timezone", "Europe/Rome",
			},
			want: map[string]any{
				"name":      "Tour",
				"starts_at": "2026-12-01T10:00:00+02:00",
				"ends_at":   "2026-12-01T12:00:00+02:00",
				"timezone":  "Europe/Rome",
			},
		},
		{
			name: "transportation",
			path: "/v1/trip/42/transportations",
			spec: transportationResource,
			args: []string{
				"create",
				"--trip", "42",
				"--name", "Flight",
				"--departure-at", "2026-12-01T10:00:00.123456Z",
				"--arrival-at", "2026-12-01T12:00:00.123456Z",
				"--departure-timezone", "Europe/Rome",
				"--arrival-timezone", "Europe/Rome",
			},
			want: map[string]any{
				"name":               "Flight",
				"departure_at":       "2026-12-01T10:00:00.123456Z",
				"arrival_at":         "2026-12-01T12:00:00.123456Z",
				"departure_timezone": "Europe/Rome",
				"arrival_timezone":   "Europe/Rome",
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != tt.path {
					t.Errorf("request = %s %s, want POST %s", r.Method, r.URL.Path, tt.path)
				}
				if got := r.URL.Query().Get("fields!"); got != "documents,emails" {
					t.Errorf("fields! = %q, want documents,emails", got)
				}
				if got := r.Header.Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q, want application/json", got)
				}
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				var payload map[string]any
				if err := json.Unmarshal(raw, &payload); err != nil {
					t.Errorf("decode body: %v", err)
					return
				}
				for key, want := range tt.want {
					if payload[key] != want {
						t.Errorf("%s = %v, want %v", key, payload[key], want)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":9,"name":"ok"}`))
			})

			if err := a.resource(context.Background(), tt.spec, tt.args); err != nil {
				t.Fatalf("%s create failed: %v", tt.spec.Plural, err)
			}
		})
	}
}

func TestExpensesDoNotGetTripDataFieldExclusions(t *testing.T) {
	a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("fields!"); got != "" {
			t.Errorf("fields! = %q, want empty", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":9,"title":"Lunch"}`))
	})

	if err := a.resource(context.Background(), expenseResource, []string{"show", "--trip", "42", "9"}); err != nil {
		t.Fatalf("expenses show failed: %v", err)
	}
}

func singleRequestApp(t *testing.T, handler http.HandlerFunc) *app {
	t.Helper()
	var calls atomic.Int32
	a, closeServer := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		handler(w, r)
	})
	t.Cleanup(func() {
		closeServer()
		if got := calls.Load(); got != 1 {
			t.Errorf("API requests = %d, want 1", got)
		}
	})
	return a
}

func testAPIApp(t *testing.T, handler http.HandlerFunc) (*app, func()) {
	t.Helper()
	server := httptest.NewServer(handler)
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	return &app{
		stdout: stdout,
		stderr: stderr,
		client: api.NewClient(server.URL, "test-token"),
		out:    output.Options{JSON: true},
	}, server.Close
}

func TestCLIRejectsSubscriptionUpdatesIncludingRawAndJSON(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("subscription update reached the API")
	})
	defer cleanup()
	for _, args := range [][]string{
		{"update", "--set", "is_premium=true"},
		{"update", "--data", `{"is_premium":false}`},
		{"update", "--set", "premium_expiration_date=2099-01-01T00:00:00Z"},
	} {
		if err := a.me(context.Background(), args); err == nil || !strings.Contains(err.Error(), "subscription status") {
			t.Fatalf("me %v: error = %v", args, err)
		}
	}
	for _, args := range [][]string{
		{"PATCH", "/v1/me", "--data", `{"is_premium":true}`},
		{"PATCH", "/v1/me", "--set", "is_premium=false"},
		{"PUT", "/v1/me", "--set", "premium_expiration_date=2099-01-01T00:00:00Z"},
	} {
		if err := a.rawRequest(context.Background(), args); err == nil || !strings.Contains(err.Error(), "subscription status") {
			t.Fatalf("request %v: error = %v", args, err)
		}
	}
}

func TestLoginUsesEffectiveBaseAndLogoutClearsLocalState(t *testing.T) {
	t.Setenv("TRIPSY_PASSWORD", "")
	t.Setenv("TRIPSY_AUTH_BACKEND", "file")
	t.Setenv("TRIPSY_CONFIG_DIR", t.TempDir())
	t.Setenv("TRIPSY_TOKEN", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" {
			w.Write([]byte(`{"token":"example"}`))
			return
		}
		if r.URL.Path != "/auth/logout/" {
			t.Error("unexpected route")
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	t.Setenv("TRIPSY_API_BASE", server.URL)
	if Run([]string{"auth", "login", "--username", "sample"}, strings.NewReader("example\n"), io.Discard, io.Discard) != 0 {
		t.Fatal("login failed")
	}
	saved, err := os.ReadFile(filepath.Join(os.Getenv("TRIPSY_CONFIG_DIR"), "credentials.json"))
	if err != nil || !bytes.Contains(saved, []byte(server.URL)) {
		t.Fatal("login did not save the effective API base")
	}
	t.Setenv("TRIPSY_API_BASE", "")
	var stderr bytes.Buffer
	if Run([]string{"auth", "logout"}, nil, io.Discard, &stderr) != 1 || !strings.Contains(stderr.String(), "local credentials cleared") {
		t.Fatal("expected partial logout result")
	}
	var out bytes.Buffer
	if Run([]string{"auth", "status"}, nil, &out, io.Discard) != 0 || !strings.Contains(out.String(), `"authenticated": false`) {
		t.Fatal("expected local logout")
	}
}

func TestHelpAndQuietVersion(t *testing.T) {
	run := func(args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if code := Run(args, nil, &out, &stderr); code != 0 {
			t.Fatalf("%v exited %d: %s", args, code, &stderr)
		}
		return out.String()
	}
	if got := run("--help", "--agent"); got != run("help", "--agent") || !strings.Contains(got, "Agent command catalog") {
		t.Error("agent help should return the same catalog for both spellings")
	}
	for _, pair := range [][2]string{{"trip", "trips"}, {"docs", "documents"}, {"category", "categories"}} {
		if run(pair[0], "--help") != run("help", pair[1]) {
			t.Errorf("help differs for %v", pair)
		}
	}
	var version map[string]string
	if err := json.Unmarshal([]byte(run("--version", "--quiet")), &version); err != nil || version["version"] != Version || len(version) != 3 {
		t.Errorf("quiet version = %v, error = %v", version, err)
	}
}

func TestDuplicateCategoryHasNoCreateOrShowSuggestion(t *testing.T) {
	a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	if err := a.categories(t.Context(), []string{"create", "--name", "Coffee"}); err != nil {
		t.Fatal(err)
	}
	var result output.Envelope
	if err := json.Unmarshal(a.stdout.(*bytes.Buffer).Bytes(), &result); err != nil || !result.OK || result.Summary != "Category already exists" || len(result.Breadcrumbs) != 0 {
		t.Fatalf("duplicate category result = %+v, error = %v", result, err)
	}
}

func TestExpenseListCreateSuggestion(t *testing.T) {
	list := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"results":[]}`)
	})
	if err := list.resource(t.Context(), expenseResource, []string{"list", "--trip", "42"}); err != nil {
		t.Fatal(err)
	}
	var result output.Envelope
	if err := json.Unmarshal(list.stdout.(*bytes.Buffer).Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	for _, crumb := range result.Breadcrumbs {
		if crumb.Action != "create" {
			continue
		}
		create := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
			var fields map[string]any
			if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
				t.Error(err)
			}
			if r.Method != "POST" || r.URL.Path != "/v1/trip/42/expenses" || fields["title"] != "Coffee" || fields["price"] != 3.5 || fields["currency"] != "EUR" || fields["date"] != "2026-06-01" {
				t.Errorf("unexpected expense request %s %s %v", r.Method, r.URL, fields)
			}
			io.WriteString(w, `{"id":9}`)
		})
		cmd := strings.NewReplacer("<title>", "Coffee", "<price>", "3.50", "<currency>", "EUR", "<YYYY-MM-DD>", "2026-06-01").Replace(crumb.Cmd)
		create.args = strings.Fields(strings.TrimPrefix(cmd, "tripsy "))
		if err := create.execute(t.Context()); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("expense list missing create suggestion")
}
