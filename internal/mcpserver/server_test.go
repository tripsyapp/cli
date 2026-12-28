package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/config"
)

func TestListToolsIncludesCoreTripsySurface(t *testing.T) {
	session, cleanup := connectTestSession(t, "test-token", http.NotFoundHandler())
	defer cleanup()

	res, err := session.ListTools(testContext(t), nil)
	if err != nil {
		t.Fatalf("ListTools() failed: %v", err)
	}

	allowedToolName := regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	for _, tool := range res.Tools {
		if !allowedToolName.MatchString(tool.Name) {
			t.Fatalf("tool name %q contains characters rejected by common MCP clients", tool.Name)
		}
		if tool.Annotations == nil {
			t.Fatalf("tool %q is missing annotations", tool.Name)
		}
		if tool.Annotations.OpenWorldHint == nil {
			t.Fatalf("tool %q is missing openWorldHint", tool.Name)
		}
		if tool.Annotations.DestructiveHint == nil {
			t.Fatalf("tool %q is missing destructiveHint", tool.Name)
		}
		outputSchema := outputSchemaString(t, tool)
		if !strings.Contains(outputSchema, "summary") || !strings.Contains(outputSchema, "status_code") || !strings.Contains(outputSchema, "data") {
			t.Fatalf("tool %q output schema should describe the standard response envelope: %s", tool.Name, outputSchema)
		}
		if !*tool.Annotations.OpenWorldHint && !strings.Contains(tool.Description, "Closed-world:") {
			t.Fatalf("tool %q description should explain closed-world safety hint: %q", tool.Name, tool.Description)
		}
		if *tool.Annotations.DestructiveHint && !strings.Contains(tool.Description, "Destructive:") {
			t.Fatalf("tool %q description should explain destructive safety hint: %q", tool.Name, tool.Description)
		}
	}

	// Check externally visible field names instead of matching descriptions.
	for name, fields := range map[string][]string{
		"tripsy_categories_create":      {"icon_name", "color"},
		"tripsy_trips_create":           {"cover_image_url", "starts_at", "ends_at"},
		"tripsy_activities_create":      {"activity_type", "latitude", "longitude", "provider_reservation_code"},
		"tripsy_hostings_create":        {"timezone", "provider_reservation_code"},
		"tripsy_transportations_create": {"transportation_type", "departure_timezone", "arrival_timezone", "transport_number", "provider_reservation_code"},
		"tripsy_collaborators_invite":   {"permissions"},
		"tripsy_collaborators_update":   {"permissions", "user_id"},
	} {
		tool := findTool(res.Tools, name)
		if tool == nil {
			t.Fatalf("missing tool %s", name)
		}
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		}
		if err := json.Unmarshal([]byte(toolSchemaString(t, tool)), &schema); err != nil {
			t.Fatal(err)
		}
		if name == "tripsy_transportations_create" {
			guidance := schema.Properties["transport_number"].Description
			if !strings.Contains(guidance, "service number") || !strings.Contains(guidance, "provider_reservation_code") {
				t.Errorf("transport_number should distinguish booking references from service numbers: %q", guidance)
			}
		}
		for _, field := range fields {
			if _, ok := schema.Properties[field]; !ok {
				t.Errorf("%s missing input %q", name, field)
			}
		}
	}
}

func TestTripsListKeepsOwnershipAndDateContextFields(t *testing.T) {
	var called atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path == "/v1/me" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":7}`))
			return
		}
		if r.URL.Path != "/v2/trips/" {
			t.Errorf("path = %s, want /v2/trips/", r.URL.Path)
		}
		query := r.URL.Query()
		if got := query.Get("fields"); got != "ends_at,guests,has_dates,id,name,owner,starts_at" {
			t.Errorf("fields = %q, want travelling/date context fields preserved", got)
		}
		if got := query.Get("fields!"); got != "" {
			t.Errorf("fields! = %q, want empty", got)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"id":42,"name":"Shared trip","has_dates":false,"starts_at":"2026-06-01","ends_at":"2026-06-03","owner":8,"guests":[{"id":7,"permissions":{"is_travelling":true}}]}]}`))
	})
	session, cleanup := connectTestSession(t, "test-token", handler)
	defer cleanup()

	res := callTool(t, session, "tripsy_trips_list", map[string]any{
		"fields":         []string{"name", "id"},
		"fields_exclude": []string{"owner", "guests", "has_dates"},
	})
	if res.IsError {
		t.Fatalf("tool returned error: %s", toolText(res))
	}
	if called.Load() != 2 {
		t.Fatalf("handler called %d times, want 2", called.Load())
	}

	structured := structuredMap(t, res)
	summary := fmt.Sprint(structured["summary"])
	if !strings.Contains(summary, "user is travelling") || !strings.Contains(summary, "has_dates is authoritative") {
		t.Fatalf("summary = %q, want travelling and has_dates guidance", summary)
	}
}

func TestTripsFollowingListFiltersNonTravellingTrips(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.RequestURI() {
		case "/v1/me":
			_, _ = w.Write([]byte(`{"id":7}`))
		case "/v2/trips/":
			_, _ = w.Write([]byte(`{"count":2,"next":null,"previous":null,"results":[{"id":42,"name":"Following","owner":8,"guests":[{"id":7,"permissions":{"is_travelling":false}}]},{"id":43,"name":"Travelling","owner":8,"guests":[{"id":7,"permissions":{"is_travelling":true}}]}]}`))
		default:
			t.Errorf("unexpected request URI: %s", r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	})
	session, cleanup := connectTestSession(t, "test-token", handler)
	defer cleanup()

	res := callTool(t, session, "tripsy_trips_following_list", map[string]any{})
	if res.IsError {
		t.Fatalf("tool returned error: %s", toolText(res))
	}

	structured := structuredMap(t, res)
	data := structured["data"].(map[string]any)
	items := data["results"].([]any)
	if len(items) != 1 {
		t.Fatalf("results len = %d, want 1", len(items))
	}
	if got := items[0].(map[string]any)["name"]; got != "Following" {
		t.Fatalf("name = %v, want Following", got)
	}
}

func TestItineraryGuidanceReturnsTripCreationRules(t *testing.T) {
	session, cleanup := connectTestSession(t, "test-token", http.NotFoundHandler())
	defer cleanup()

	res := callTool(t, session, "tripsy_itinerary_guidance", map[string]any{})
	if res.IsError {
		t.Fatalf("tool returned error: %s", toolText(res))
	}

	text := toolText(res)
	for _, want := range []string{
		"cover_image_url",
		"https://images.unsplash.com/photo-",
		"one Tripsy item per actual stop",
		"UTC ISO-8601 timestamps",
		"convert departure_at with departure_timezone and arrival_at with arrival_timezone",
		"airport IATA codes",
		"transportation_type transfer",
		"need to be undone",
		"tripsy_categories_list",
		"only valid on Activity objects",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("itinerary guidance missing %q in: %s", want, text)
		}
	}
}

func TestNewRequestTokenOnlyIgnoresServerTokenSources(t *testing.T) {
	t.Setenv("TRIPSY_AUTH_BACKEND", "file")
	t.Setenv("TRIPSY_TOKEN", "env-token")
	dir := t.TempDir()
	store := config.NewStore(dir)
	if err := store.SaveCredentials(config.Credentials{Token: "stored-token", BaseURL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}

	_, info, err := New(Options{
		ConfigDir:        dir,
		Token:            "option-token",
		RequestTokenOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.HasToken {
		t.Fatal("HasToken = true, want false in request-token-only mode")
	}
	if info.APIBase != "https://example.com" {
		t.Fatalf("APIBase = %q, want non-secret stored base URL", info.APIBase)
	}
}

func TestTripCreateSendsAuthenticatedTripsyRequest(t *testing.T) {
	var called atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/trips" {
			t.Errorf("path = %s, want /v1/trips", r.URL.Path)
		}
		if got := r.URL.Query().Get("fields!"); got != "documents,emails" {
			t.Errorf("fields! = %q, want documents,emails", got)
		}
		if got := r.Header.Get("Authorization"); got != "Token test-token" {
			t.Errorf("Authorization = %q, want Token test-token", got)
		}

		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body["name"] != "Copenhagen" {
			t.Errorf("body name = %v, want Copenhagen", body["name"])
		}
		if got := fmt.Sprint(body["cover_image_url"]); !strings.HasPrefix(got, "https://images.unsplash.com/photo-") {
			t.Errorf("cover_image_url = %q, want direct Unsplash image URL", got)
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":42,"name":"Copenhagen"}`))
	})
	session, cleanup := connectTestSession(t, "test-token", handler)
	defer cleanup()

	res := callTool(t, session, "tripsy_trips_create", map[string]any{
		"data": map[string]any{
			"name":            "Copenhagen",
			"timezone":        "Europe/Copenhagen",
			"cover_image_url": "https://images.unsplash.com/photo-1723596807374-5cfbe183a820?ixid=abc&ixlib=rb-4.1.0",
		},
	})
	if res.IsError {
		t.Fatalf("tool returned error: %s", toolText(res))
	}
	if called.Load() != 1 {
		t.Fatalf("handler called %d times, want 1", called.Load())
	}

	structured := structuredMap(t, res)
	if got := fmt.Sprint(structured["status_code"]); got != "201" {
		t.Fatalf("status_code = %s, want 201", got)
	}
	if structured["summary"] != "Trip created" {
		t.Fatalf("summary = %v, want Trip created", structured["summary"])
	}
	data := structured["data"].(map[string]any)
	if data["name"] != "Copenhagen" {
		t.Fatalf("data.name = %v, want Copenhagen", data["name"])
	}
}

func TestCategoryCreateSendsAuthenticatedTripsyRequest(t *testing.T) {
	var called atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := called.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/categories" {
			t.Errorf("path = %s, want /v1/categories", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Token test-token" {
			t.Errorf("Authorization = %q, want Token test-token", got)
		}

		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		for key, want := range map[string]any{
			"name":      "Golf Clubs",
			"slug":      "golf-clubs",
			"icon_name": "golf",
			"color":     "AABBCC",
		} {
			if body[key] != want {
				t.Errorf("body[%s] = %v, want %v", key, body[key], want)
			}
		}

		if attempt == 2 {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":12,"owner":1,"slug":"golf-clubs","icon_name":"golf","name":"Golf Clubs","color":"AABBCC"}`))
	})
	session, cleanup := connectTestSession(t, "test-token", handler)
	defer cleanup()

	args := map[string]any{
		"name":      "Golf Clubs",
		"slug":      "golf-clubs",
		"icon_name": "golf",
		"color":     "AABBCC",
	}
	res := callTool(t, session, "tripsy_categories_create", args)
	if res.IsError {
		t.Fatalf("tool returned error: %s", toolText(res))
	}
	if called.Load() != 1 {
		t.Fatalf("handler called %d times, want 1", called.Load())
	}

	structured := structuredMap(t, res)
	if got := fmt.Sprint(structured["status_code"]); got != "201" {
		t.Fatalf("status_code = %s, want 201", got)
	}
	if structured["summary"] != "Category created" {
		t.Fatalf("summary = %v, want Category created", structured["summary"])
	}
	duplicate := callTool(t, session, "tripsy_categories_create", args)
	if duplicate.IsError {
		t.Fatal(toolText(duplicate))
	}
	got := structuredMap(t, duplicate)
	if called.Load() != 2 || fmt.Sprint(got["status_code"]) != "200" || got["data"] != nil || got["summary"] != "Category already exists" {
		t.Fatalf("unexpected duplicate category response: %v", got)
	}
}

func TestTripCreateRejectsShortUnsplashPhotoID(t *testing.T) {
	var called atomic.Int32
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		t.Errorf("API should not be called with an invalid cover_image_url")
	}))
	defer cleanup()

	res := callTool(t, session, "tripsy_trips_create", map[string]any{
		"name":            "Copenhagen",
		"cover_image_url": "https://images.unsplash.com/photo-nWdsya5_Yms?ixlib=rb-4.1.0",
	})
	if !res.IsError {
		t.Fatalf("expected tool error for invalid cover_image_url, got: %s", toolText(res))
	}
	if !strings.Contains(toolText(res), "numeric Unsplash photo asset path") || !strings.Contains(toolText(res), "photo-nWdsya5_Yms") {
		t.Fatalf("error text = %q, want specific Unsplash URL guidance", toolText(res))
	}
	if called.Load() != 0 {
		t.Fatalf("handler called %d times, want 0", called.Load())
	}
}

func TestTypedCreatePayloadsIncludeProviderReservationCode(t *testing.T) {
	activity := activityCreatePayload(activityCreateInput{
		Name:                    "Colosseum Tour",
		ProviderReservationCode: "TOUR-987654",
	})
	if activity["provider_reservation_code"] != "TOUR-987654" {
		t.Fatalf("activity provider_reservation_code = %v, want TOUR-987654", activity["provider_reservation_code"])
	}

	hosting := hostingCreatePayload(hostingCreateInput{
		Name:                    "Hotel Eden",
		ProviderReservationCode: "HTL-123456",
	})
	if hosting["provider_reservation_code"] != "HTL-123456" {
		t.Fatalf("hosting provider_reservation_code = %v, want HTL-123456", hosting["provider_reservation_code"])
	}

	transportation := transportationCreatePayload(transportationCreateInput{
		TransportationType:      "airplane",
		TransportNumber:         "AZ609",
		ProviderReservationCode: "PNRABC",
	})
	if transportation["provider_reservation_code"] != "PNRABC" {
		t.Fatalf("transportation provider_reservation_code = %v, want PNRABC", transportation["provider_reservation_code"])
	}
	if transportation["transport_number"] != "AZ609" {
		t.Fatalf("transportation transport_number = %v, want AZ609", transportation["transport_number"])
	}
}

func TestActivityCreateRequiresCoordinates(t *testing.T) {
	var called atomic.Int32
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		t.Errorf("API should not be called when activity coordinates are missing")
	}))
	defer cleanup()

	for _, tt := range []struct {
		name string
		args map[string]any
		want []string
	}{
		{
			name: "missing both",
			args: map[string]any{
				"trip_id":       "42",
				"name":          "Colosseum Tour",
				"activity_type": "tour",
			},
			want: []string{"required", "latitude", "longitude"},
		},
		{
			name: "missing longitude",
			args: map[string]any{
				"trip_id":       "42",
				"name":          "Colosseum Tour",
				"activity_type": "tour",
				"latitude":      41.8902,
			},
			want: []string{"required", "longitude"},
		},
		{
			name: "data cannot bypass required top-level coordinates",
			args: map[string]any{
				"trip_id": "42",
				"data": map[string]any{
					"name":      "Colosseum Tour",
					"latitude":  41.8902,
					"longitude": 12.4922,
				},
			},
			want: []string{"required", "latitude", "longitude"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := callTool(t, session, "tripsy_activities_create", tt.args)
			if !res.IsError {
				t.Fatalf("expected tool error for missing coordinates, got: %s", toolText(res))
			}
			for _, want := range tt.want {
				if !strings.Contains(toolText(res), want) {
					t.Fatalf("error text = %q, want %q", toolText(res), want)
				}
			}
		})
	}

	if called.Load() != 0 {
		t.Fatalf("handler called %d times, want 0", called.Load())
	}
}

func TestActivityCreateForwardsZeroCoordinates(t *testing.T) {
	var called atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/trip/42/activities" {
			t.Errorf("path = %s, want /v1/trip/42/activities", r.URL.Path)
		}

		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body["latitude"] != 0.0 || body["longitude"] != 12.4922 {
			t.Errorf("coordinates not forwarded: %#v", body)
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":101,"name":"Colosseum Tour"}`))
	})
	session, cleanup := connectTestSession(t, "test-token", handler)
	defer cleanup()

	res := callTool(t, session, "tripsy_activities_create", map[string]any{
		"trip_id":       "42",
		"name":          "Colosseum Tour",
		"activity_type": "tour",
		"data":          map[string]any{"latitude": 45.0, "longitude": -74.0},
		"latitude":      0.0,
		"longitude":     12.4922,
	})
	if res.IsError {
		t.Fatalf("tool returned error: %s", toolText(res))
	}
	if called.Load() != 1 {
		t.Fatalf("handler called %d times, want 1", called.Load())
	}
}

func TestRequireActivityCoordinatesValidatesPayload(t *testing.T) {
	for _, tt := range []struct {
		name    string
		payload map[string]any
		want    string
	}{
		{
			name:    "missing latitude",
			payload: map[string]any{"longitude": 12.4922},
			want:    "latitude is required",
		},
		{
			name:    "missing longitude",
			payload: map[string]any{"latitude": 41.8902},
			want:    "longitude is required",
		},
		{
			name:    "non numeric latitude",
			payload: map[string]any{"latitude": "41.8902", "longitude": 12.4922},
			want:    "latitude is required",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := requireActivityCoordinates(tt.payload)
			if err == nil {
				t.Fatal("expected coordinate validation error")
			}
			if !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "Tripsy map is populated") {
				t.Fatalf("error = %q, want %q and map guidance", err.Error(), tt.want)
			}
		})
	}

	if err := requireActivityCoordinates(map[string]any{"latitude": 0, "longitude": 0}); err != nil {
		t.Fatalf("zero coordinates should be valid: %v", err)
	}
}

func TestTransportationCreateAcceptsTypedTransferFields(t *testing.T) {
	var called atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/trip/42/transportations" {
			t.Errorf("path = %s, want /v1/trip/42/transportations", r.URL.Path)
		}
		if got := r.URL.Query().Get("fields!"); got != "documents,emails" {
			t.Errorf("fields! = %q, want documents,emails", got)
		}

		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		for key, want := range map[string]any{
			"name":                  "Transfer to Hotel Eden",
			"transportation_type":   "transfer",
			"departure_latitude":    41.8003,
			"departure_longitude":   12.2389,
			"arrival_latitude":      41.9081,
			"arrival_longitude":     12.4882,
			"departure_description": "Rome Fiumicino Airport",
			"departure_address":     "Via dell'Aeroporto di Fiumicino, 00054 Fiumicino RM, Italy",
			"arrival_description":   "Hotel Eden",
			"arrival_address":       "Via Ludovisi 49, 00187 Rome, Italy",
		} {
			if body[key] != want {
				t.Errorf("body[%s] = %v, want %v", key, body[key], want)
			}
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":303,"name":"Transfer to Hotel Eden"}`))
	})
	session, cleanup := connectTestSession(t, "test-token", handler)
	defer cleanup()

	res := callTool(t, session, "tripsy_transportations_create", map[string]any{
		"trip_id":               "42",
		"name":                  "Transfer to Hotel Eden",
		"transportation_type":   "transfer",
		"departure_description": "Rome Fiumicino Airport",
		"departure_address":     "Via dell'Aeroporto di Fiumicino, 00054 Fiumicino RM, Italy",
		"departure_latitude":    41.8003,
		"departure_longitude":   12.2389,
		"arrival_description":   "Hotel Eden",
		"arrival_address":       "Via Ludovisi 49, 00187 Rome, Italy",
		"arrival_latitude":      41.9081,
		"arrival_longitude":     12.4882,
	})
	if res.IsError {
		t.Fatalf("tool returned error: %s", toolText(res))
	}
	if called.Load() != 1 {
		t.Fatalf("handler called %d times, want 1", called.Load())
	}
}

func TestTypedToolEscapesPathIDs(t *testing.T) {
	var called atomic.Int32
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		if r.URL.EscapedPath() != "/v1/trips/a%2Fb" {
			t.Errorf("escaped path = %s, want /v1/trips/a%%2Fb", r.URL.EscapedPath())
		}
		if got := r.URL.Query().Get("fields!"); got != "documents,emails" {
			t.Errorf("fields! = %q, want documents,emails", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"a/b"}`))
	}))
	defer cleanup()

	res := callTool(t, session, "tripsy_trips_show", map[string]any{"id": "a/b"})
	if res.IsError {
		t.Fatalf("tool returned error: %s", toolText(res))
	}
	if called.Load() != 1 {
		t.Fatalf("handler called %d times, want 1", called.Load())
	}
}

func TestRemoteBearerTokenOverridesStoredMCPToken(t *testing.T) {
	var called atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		if got := r.Header.Get("Authorization"); got != "Token remote-token" {
			t.Errorf("Authorization = %q, want Token remote-token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer apiServer.Close()

	service := &service{client: api.NewClient(apiServer.URL, "stored-token"), store: config.NewStore(t.TempDir())}
	req := &mcp.CallToolRequest{
		Extra: &mcp.RequestExtra{
			TokenInfo: &auth.TokenInfo{Extra: map[string]any{tokenInfoTripsyTokenKey: "remote-token"}},
		},
	}
	res, err := service.do(testContext(t), req, "GET", "/v1/trips", nil, nil, "Trips")
	if err != nil {
		t.Fatalf("do() failed: %v", err)
	}
	if called.Load() != 1 {
		t.Fatalf("handler called %d times, want 1", called.Load())
	}
	if got := res.(map[string]any)["summary"]; got != "Trips" {
		t.Fatalf("summary = %v, want Trips", got)
	}
}

func TestRemoteOAuthBearerTokenUsesBearerScheme(t *testing.T) {
	var called atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		if got := r.Header.Get("Authorization"); got != "Bearer oauth-token" {
			t.Errorf("Authorization = %q, want Bearer oauth-token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer apiServer.Close()

	service := &service{client: api.NewClient(apiServer.URL, "stored-token"), store: config.NewStore(t.TempDir())}
	req := &mcp.CallToolRequest{
		Extra: &mcp.RequestExtra{
			TokenInfo: &auth.TokenInfo{Extra: map[string]any{
				tokenInfoTripsyTokenKey: "oauth-token",
				tokenInfoAuthSchemeKey:  "Bearer",
			}},
		},
	}
	if _, err := service.do(testContext(t), req, "GET", "/v1/trips", nil, nil, "Trips"); err != nil {
		t.Fatalf("do() failed: %v", err)
	}
	if called.Load() != 1 {
		t.Fatalf("handler called %d times, want 1", called.Load())
	}
}

func TestOAuthBearerTokenVerifierValidatesUserinfo(t *testing.T) {
	userinfoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer valid-oauth-token" {
			t.Errorf("Authorization = %q, want Bearer valid-oauth-token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sub":"user-uuid","email":"user@example.com"}`))
	}))
	defer userinfoServer.Close()

	info, err := oauthBearerTokenVerifier(userinfoServer.URL)(testContext(t), "valid-oauth-token", httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if err != nil {
		t.Fatalf("oauthBearerTokenVerifier() failed: %v", err)
	}
	if info.UserID != "user-uuid" {
		t.Fatalf("UserID = %q, want user-uuid", info.UserID)
	}
	if got := info.Extra[tokenInfoAuthSchemeKey]; got != "Bearer" {
		t.Fatalf("auth scheme = %v, want Bearer", got)
	}
}

func TestHostedTokenVerifierPrefersOAuthAccessToken(t *testing.T) {
	var apiCalls atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		apiCalls.Add(1)
		http.Error(w, "unexpected Tripsy token validation", http.StatusInternalServerError)
	}))
	defer apiServer.Close()

	userinfoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer oauth-token" {
			t.Errorf("Authorization = %q, want Bearer oauth-token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sub":"oauth-user"}`))
	}))
	defer userinfoServer.Close()

	info, err := HostedTokenVerifier(apiServer.URL, userinfoServer.URL)(testContext(t), "oauth-token", httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if err != nil {
		t.Fatalf("HostedTokenVerifier() failed: %v", err)
	}
	if got := info.Extra[tokenInfoAuthSchemeKey]; got != "Bearer" {
		t.Fatalf("auth scheme = %v, want Bearer", got)
	}
	if got := apiCalls.Load(); got != 0 {
		t.Fatalf("Tripsy API called %d times, want 0", got)
	}
}

func TestHostedTokenVerifierFallsBackToTripsyToken(t *testing.T) {
	var userinfoCalls atomic.Int32
	userinfoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		userinfoCalls.Add(1)
		http.Error(w, "invalid OAuth token", http.StatusUnauthorized)
	}))
	defer userinfoServer.Close()

	var apiCalls atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalls.Add(1)
		if got := r.Header.Get("Authorization"); got != "Token tripsy-token" {
			t.Errorf("Authorization = %q, want Token tripsy-token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":42}`))
	}))
	defer apiServer.Close()

	verifier := HostedTokenVerifier(apiServer.URL, userinfoServer.URL)
	for range 2 {
		info, err := verifier(testContext(t), "tripsy-token", httptest.NewRequest(http.MethodPost, "/mcp", nil))
		if err != nil {
			t.Fatalf("HostedTokenVerifier() failed: %v", err)
		}
		if got := info.Extra[tokenInfoAuthSchemeKey]; got != "Token" {
			t.Fatalf("auth scheme = %v, want Token", got)
		}
	}
	if got := userinfoCalls.Load(); got != 2 {
		t.Fatalf("userinfo called %d times, want 2", got)
	}
	if got := apiCalls.Load(); got != 2 {
		t.Fatalf("Tripsy API called %d times, want 2", got)
	}
}

func TestHostedTokenVerifierDoesNotFallbackAfterOAuthServerError(t *testing.T) {
	userinfoServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "upstream unavailable", http.StatusInternalServerError)
	}))
	defer userinfoServer.Close()

	var apiCalls atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		apiCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":42}`))
	}))
	defer apiServer.Close()

	_, err := HostedTokenVerifier(apiServer.URL, userinfoServer.URL)(testContext(t), "token", httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if err == nil {
		t.Fatal("HostedTokenVerifier() succeeded, want userinfo error")
	}
	if got := apiCalls.Load(); got != 0 {
		t.Fatalf("Tripsy API called %d times, want 0", got)
	}
}

func TestBearerTokenVerifierRechecksTripsyToken(t *testing.T) {
	var calls atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if got := r.Header.Get("Authorization"); got != "Token repeat-token" {
			t.Errorf("Authorization = %q, want Token repeat-token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":42}`))
	}))
	defer apiServer.Close()

	verifier := BearerTokenVerifier(apiServer.URL)
	for i := 0; i < 3; i++ {
		info, err := verifier(testContext(t), "repeat-token", httptest.NewRequest(http.MethodPost, "/mcp", nil))
		if err != nil {
			t.Fatalf("verifier() failed on call %d: %v", i, err)
		}
		if info.UserID != "42" {
			t.Fatalf("UserID = %q, want 42", info.UserID)
		}
		if got := info.Extra[tokenInfoTripsyTokenKey]; got != "repeat-token" {
			t.Fatalf("stored token = %v, want repeat-token", got)
		}
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("upstream calls = %d, want 3", got)
	}
}

func TestActivitiesListSendsFilters(t *testing.T) {
	var called atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/v2/trip/42/activities/" {
			t.Errorf("path = %s, want /v2/trip/42/activities/", r.URL.Path)
		}
		query := r.URL.Query()
		if got := query.Get("fields"); got != "id,name" {
			t.Errorf("fields = %q, want id,name", got)
		}
		if got := query.Get("fields!"); got != "documents" {
			t.Errorf("fields! = %q, want documents", got)
		}
		if got := query.Get("activityType"); got != "museum" {
			t.Errorf("activityType = %q, want museum", got)
		}
		if got := query.Get("deleted"); got != "true" {
			t.Errorf("deleted = %q, want true", got)
		}
		if got := query.Get("updatedSince"); got != "2026-04-01T00:00:00Z" {
			t.Errorf("updatedSince = %q, want timestamp", got)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[]}`))
	})
	session, cleanup := connectTestSession(t, "test-token", handler)
	defer cleanup()

	res := callTool(t, session, "tripsy_activities_list", map[string]any{
		"trip_id":        "42",
		"fields":         []string{"name", "id"},
		"fields_exclude": []string{"documents"},
		"activity_type":  "museum",
		"deleted":        true,
		"updated_since":  "2026-04-01T00:00:00Z",
	})
	if res.IsError {
		t.Fatalf("tool returned error: %s", toolText(res))
	}
	if called.Load() != 1 {
		t.Fatalf("handler called %d times, want 1", called.Load())
	}
	if got := structuredMap(t, res)["summary"]; got != "Activities" {
		t.Fatalf("summary = %v, want Activities", got)
	}
}

func TestToolsRequireTokenBeforeCallingAPI(t *testing.T) {
	session, cleanup := connectTestSession(t, "", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("unauthenticated tool reached the API")
	}))
	defer cleanup()
	for name, args := range map[string]map[string]any{
		"tripsy_trips_list":            {},
		"tripsy_guests_favorites_list": {},
		"tripsy_inbox_list":            {},
		"tripsy_inbox_show":            {"id": "55"},
		"tripsy_inbox_update":          {"id": "55", "subject": "Renamed booking"},
		"tripsy_inbox_delete":          {"id": "55"},
	} {
		res := callTool(t, session, name, args)
		if !res.IsError || !strings.Contains(toolText(res), "not authenticated") {
			t.Errorf("%s: expected authentication error, got %s", name, toolText(res))
		}
	}
}

func TestRawRequestRejectsUnavailableOrTypedOnlyCapabilities(t *testing.T) {
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("API should not be called for withheld MCP capabilities")
	}))
	defer cleanup()

	for _, tt := range []struct {
		path string
		want string
	}{
		{path: "https://example.com/v1/me", want: "Tripsy API path"},
		{path: "/v1/emails", want: "email endpoints"},
		{path: "/v1/automation/emails/123", want: "dedicated tripsy_inbox_list"},
		{path: "/v1/documents/123/get", want: "document endpoints"},
		{path: "/v1/trip/42/activity/9/documents", want: "document endpoints"},
		{path: "/v1/storage/uploads", want: "upload endpoints"},
		{path: "/v1/%65mails", want: "email endpoints"},
		{path: "/v1/me?name=test", want: "query"},
		{path: "/v1/me#user", want: "path"},
		{path: "/v1/trip/a%2Fb", want: "path"},
		{path: "/v1/trip/../me", want: "path"},
		{path: "/v1/trip/%zz", want: "path"},
	} {
		t.Run(tt.path, func(t *testing.T) {
			res := callTool(t, session, "tripsy_raw_request", map[string]any{
				"method": "GET",
				"path":   tt.path,
			})
			if !res.IsError {
				t.Fatalf("expected tool error for %s, got: %s", tt.path, toolText(res))
			}
			if !strings.Contains(toolText(res), tt.want) {
				t.Fatalf("error text = %q, want %q", toolText(res), tt.want)
			}
		})
	}
}

func TestRawRequestKeepsPathAndQuerySeparate(t *testing.T) {
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/v1/trip/My%20Trip/" || r.URL.Query().Get("filter") != "a+b" {
			t.Errorf("unexpected request URI: %s", r.URL.RequestURI())
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer cleanup()
	res := callTool(t, session, "tripsy_raw_request", map[string]any{
		"method": "GET", "path": "/v1/trip/My%20Trip/", "query": map[string]string{"filter": "a+b"},
	})
	if res.IsError || fmt.Sprint(structuredMap(t, res)["status_code"]) != "204" {
		t.Fatal(toolText(res))
	}
}

func TestRawRequestRejectsActivityCreateBypass(t *testing.T) {
	var called atomic.Int32
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		t.Errorf("API should not be called for raw activity creates")
	}))
	defer cleanup()

	res := callTool(t, session, "tripsy_raw_request", map[string]any{
		"method": "POST",
		"path":   "/v1/trip/42/activities",
		"data": map[string]any{
			"name": "Colosseum Tour",
		},
	})
	if !res.IsError {
		t.Fatalf("expected tool error for raw activity create, got: %s", toolText(res))
	}
	if !strings.Contains(toolText(res), "tripsy_activities_create") || !strings.Contains(toolText(res), "required latitude and longitude validation") {
		t.Fatalf("error text = %q, want typed tool validation guidance", toolText(res))
	}
	if called.Load() != 0 {
		t.Fatalf("handler called %d times, want 0", called.Load())
	}
}

// Sequential subtests can share the expensive MCP tool registration while
// installing their own API expectations before each call.
func connectTableSession(t *testing.T, opts Options) (*mcp.ClientSession, func(http.HandlerFunc)) {
	t.Helper()
	var handler atomic.Value
	handler.Store(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected API request before test case") }))
	session, cleanup := connectTestSessionOptions(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.Load().(http.HandlerFunc)(w, r)
	}), opts)
	t.Cleanup(cleanup)
	return session, func(h http.HandlerFunc) { handler.Store(h) }
}

func connectTestSession(t *testing.T, token string, handler http.Handler) (*mcp.ClientSession, func()) {
	return connectTestSessionOptions(t, token, handler, Options{})
}

func connectTestSessionOptions(t *testing.T, token string, handler http.Handler, opts Options) (*mcp.ClientSession, func()) {
	t.Helper()

	apiServer := httptest.NewServer(handler)
	opts.Version = firstNonEmpty(opts.Version, "test")
	server := NewWithClientOptions(api.NewClient(apiServer.URL, token), config.NewStore(t.TempDir()), opts)
	t.Cleanup(apiServer.Close)
	return connectInMemory(t, server)
}

func connectInMemory(t *testing.T, server *mcp.Server) (*mcp.ClientSession, func()) {
	t.Helper()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	serverSession, err := server.Connect(testContext(t), serverTransport, nil)
	if err != nil {
		t.Fatalf("server.Connect() failed: %v", err)
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	clientSession, err := client.Connect(testContext(t), clientTransport, nil)
	if err != nil {
		serverSession.Close()
		t.Fatalf("client.Connect() failed: %v", err)
	}

	cleanup := func() {
		clientSession.Close()
		serverSession.Close()
	}
	return clientSession, cleanup
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := session.CallTool(testContext(t), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%q) failed: %v", name, err)
	}
	return res
}

func findTool(tools []*mcp.Tool, name string) *mcp.Tool {
	for _, tool := range tools {
		if tool.Name == name {
			return tool
		}
	}
	return nil
}

func toolSchemaString(t *testing.T, tool *mcp.Tool) string {
	t.Helper()
	data, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatalf("marshal tool schema for %s: %v", tool.Name, err)
	}
	return string(data)
}

func outputSchemaString(t *testing.T, tool *mcp.Tool) string {
	t.Helper()
	if tool.OutputSchema == nil {
		t.Fatalf("tool %s is missing output schema", tool.Name)
	}
	data, err := json.Marshal(tool.OutputSchema)
	if err != nil {
		t.Fatalf("marshal tool output schema for %s: %v", tool.Name, err)
	}
	return string(data)
}

func structuredMap(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	switch value := res.StructuredContent.(type) {
	case map[string]any:
		return value
	case json.RawMessage:
		var out map[string]any
		if err := json.Unmarshal(value, &out); err != nil {
			t.Fatalf("unmarshal structured content: %v", err)
		}
		return out
	case []byte:
		var out map[string]any
		if err := json.Unmarshal(value, &out); err != nil {
			t.Fatalf("unmarshal structured content: %v", err)
		}
		return out
	default:
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal structured content %T: %v", value, err)
		}
		var out map[string]any
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("unmarshal structured content %T: %v", value, err)
		}
		return out
	}
}

func toolText(res *mcp.CallToolResult) string {
	for _, content := range res.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			return text.Text
		}
	}
	return ""
}

func TestMCPRejectsSubscriptionUpdatesIncludingRawRequests(t *testing.T) {
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("subscription update reached the API")
	}))
	defer cleanup()
	for _, data := range []map[string]any{{"is_premium": true}, {"is_premium": false}, {"premium_expiration_date": "2099-01-01T00:00:00Z"}} {
		for _, tool := range []string{"tripsy_me_update", "tripsy_raw_request"} {
			args := map[string]any{"data": data}
			if tool == "tripsy_raw_request" {
				args["method"], args["path"] = "PATCH", "/v1/me"
			}
			res := callTool(t, session, tool, args)
			if !res.IsError || !strings.Contains(toolText(res), "subscription status") {
				t.Fatalf("%s: expected subscription rejection, got %s", tool, toolText(res))
			}
		}
	}
}

func TestHostedIdentityAndExpiration(t *testing.T) {
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{`{}`, false},
		{`{"sub":false}`, false},
		{`{"sub":" "}`, false},
		{`{"sub":"example","exp":1}`, false},
		{`{"sub":"example","exp":null}`, false},
		{`{"sub":"example","exp":[]}`, false},
		{`{"sub":"example","exp":{}}`, false},
		{`{"sub":"example","exp":1.1}`, false},
		{fmt.Sprintf(`{"sub":"example","exp":"%d"}`, time.Now().Add(time.Minute).Unix()), true},
		{fmt.Sprintf(`{"sub":"example","exp":%d}`, time.Now().Add(time.Minute).Unix()), true},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				t.Error("unexpected API lookup")
			}
			_, _ = fmt.Fprint(w, tc.body)
		}))
		info, err := HostedTokenVerifier(server.URL, server.URL)(testContext(t), "example", nil)
		server.Close()
		if tc.valid {
			if err != nil || info.UserID != "example" || time.Until(info.Expiration) > time.Minute {
				t.Fatal("unexpected identity or expiration")
			}
		} else if err == nil {
			t.Error("expected an identity error")
		}
	}
}

func TestRequestAccountAndStatus(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = fmt.Fprint(w, `{"id":21}`)
	}))
	defer server.Close()
	ctx := testContext(t)
	s := &service{client: api.NewClient(server.URL, "sample"), store: config.NewStore(t.TempDir())}
	info, err := BearerTokenVerifier(server.URL)(ctx, "sample", nil)
	if err != nil {
		t.Fatal(err)
	}
	req := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{TokenInfo: info}}
	if id, err := currentAccountID(ctx, req, s.clientForRequest(req)); err != nil || id != "21" || calls.Load() != 1 {
		t.Error("expected verified account")
	}
	info.Extra[tokenInfoAuthSchemeKey] = "Bearer"
	info.UserID = "99"
	if id, err := currentAccountID(ctx, req, s.clientForRequest(req)); err != nil || id != "21" || calls.Load() != 2 {
		t.Error("expected API account lookup")
	}
	for _, request := range []*mcp.CallToolRequest{req, nil} {
		_, result, err := s.status(ctx, request, statusInput{})
		if err != nil {
			t.Fatal(err)
		}
		fields := result.(map[string]any)["data"].(map[string]any)
		for _, k := range []string{"config_dir", "credentials_path"} {
			if _, ok := fields[k]; ok != (request == nil) {
				t.Errorf("unexpected %s visibility", k)
			}
		}
	}
}
