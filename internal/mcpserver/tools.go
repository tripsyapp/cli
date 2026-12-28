package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/coverimage"
)

const activityCategoryHint = "Built-in activity_type slugs for Activity objects: concert, fit, general, kids, museum, note, relax, restaurant, shopping, theater, tour, event, meeting, bar, cafe, parking, amusementPark, aquarium, atm, bakery, bank, beach, brewery, campground, evCharger, fireStation, fitnessCenter, foodMarket, gasStation, hospital, laundry, library, marina, movieTheater, nationalPark, nightlife, park, pharmacy, police, postOffice, publicTransport, restroom, school, stadium, university, winery, zoo. Activity objects may also use visible custom category slugs returned by tripsy_categories_list through activity_type. Custom category slugs are only valid on Activity objects, not lodging, transportation, expense, or trip resources. MCP clients must resolve those custom slugs to display the correct activity category name, icon, and color."

const transportationCategoryHint = api.TransportationTypeGuidance

const tripTravellingAndDateHint = "With deleted=true, return all deleted IDs regardless of travel status. Active trip list results include trips where the authenticated user is travelling: owned trips and shared trips with current-user is_travelling permission. For trip dates, has_dates is authoritative: when has_dates is false, ignore starts_at and ends_at even if those fields are present."

const tripFollowingAndDateHint = "With deleted=true, return all deleted IDs regardless of travel status. Following trip list results include trips the authenticated user follows but is not travelling on, based on current-user is_travelling permission. For trip dates, has_dates is authoritative: when has_dates is false, ignore starts_at and ends_at even if those fields are present."

type emptyInput struct{}

type tripIndexInput struct {
	IncludeDates bool `json:"include_dates,omitempty" jsonschema:"Include timezone and has_dates. Only dated trips include starts_at and ends_at, which may be null."`
}

type statusInput struct {
	Verbose bool `json:"verbose,omitempty" jsonschema:"When true and authenticated, include the current Tripsy profile in the status response."`
}

type dataInput struct {
	Data map[string]any `json:"data" jsonschema:"Object of Tripsy API fields to send."`
}

type customCategoryCreateInput struct {
	Data     map[string]any `json:"data,omitempty" jsonschema:"Optional raw custom category fields. Prefer the typed top-level fields when possible; values here are merged first."`
	Name     string         `json:"name,omitempty" jsonschema:"Custom category display name, such as Golf Clubs."`
	Slug     string         `json:"slug,omitempty" jsonschema:"Custom activity category slug. When omitted, the API generates one. If the authenticated user already owns this slug, the API returns an empty 200 OK and does not create a duplicate."`
	IconName string         `json:"icon_name,omitempty" jsonschema:"Icon name metadata for this category, such as golf."`
	Color    string         `json:"color,omitempty" jsonschema:"Hex RGB color without a leading #, such as AABBCC."`
}

type customCategoryUpdateInput struct {
	ID       string         `json:"id" jsonschema:"Tripsy custom category id."`
	Data     map[string]any `json:"data,omitempty" jsonschema:"Optional raw writable custom category fields. Prefer the typed top-level fields when possible; values here are merged first."`
	Name     string         `json:"name,omitempty" jsonschema:"Custom category display name, such as Golf Clubs."`
	Slug     string         `json:"slug,omitempty" jsonschema:"Custom activity category slug."`
	IconName string         `json:"icon_name,omitempty" jsonschema:"Icon name metadata for this category, such as golf."`
	Color    string         `json:"color,omitempty" jsonschema:"Hex RGB color without a leading #, such as AABBCC."`
}

// The SDK sends decoding errors directly to clients, before the handler
// runs. Keep integer overflow diagnostics free of Go types and raw input.
type tripDayCount int

func (n *tripDayCount) UnmarshalJSON(raw []byte) error {
	if err := json.Unmarshal(raw, (*int)(n)); err != nil {
		return clientError("number_of_days is outside the supported integer range")
	}
	return nil
}

type tripCreateInput struct {
	Data          map[string]any `json:"data,omitempty" jsonschema:"Optional raw Tripsy API fields. Prefer the typed top-level fields when possible; values here are merged first."`
	Name          string         `json:"name,omitempty" jsonschema:"Trip name, such as Italy or Lisbon Birthday Weekend."`
	Timezone      string         `json:"timezone,omitempty" jsonschema:"Primary IANA timezone for the trip, such as Europe/Rome."`
	Description   string         `json:"description,omitempty" jsonschema:"Optional trip description."`
	StartsAt      string         `json:"starts_at,omitempty" jsonschema:"Trip start date as YYYY-MM-DD, for example 2026-06-01."`
	EndsAt        string         `json:"ends_at,omitempty" jsonschema:"Trip end date as YYYY-MM-DD, for example 2026-06-15."`
	CoverImageURL string         `json:"cover_image_url,omitempty" jsonschema:"Destination-specific real direct Unsplash CDN URL copied from an image result, for example https://images.unsplash.com/photo-1562869929-bda0650edb1f?ixid=...&ixlib=rb-4.1.0. Must use an images.unsplash.com/photo-<numeric timestamp>-<asset hash> path; do not use unsplash.com/photos/... or short IDs such as photo-nWdsya5_Yms. If the client has external URL access, check that the image URL is reachable and not a 404 before saving it."`
	HasDates      *bool          `json:"has_dates,omitempty" jsonschema:"Whether the trip has explicit dates."`
	NumberOfDays  *tripDayCount  `json:"number_of_days,omitempty" jsonschema:"Number of days for an undated trip."`
	Hidden        *bool          `json:"hidden,omitempty" jsonschema:"Whether the trip should be hidden."`
}

type activityCreateInput struct {
	TripID                  string         `json:"trip_id" jsonschema:"Tripsy trip id."`
	Data                    map[string]any `json:"data,omitempty" jsonschema:"Optional raw activity fields. Prefer the typed top-level fields when possible; values here are merged first."`
	Name                    string         `json:"name,omitempty" jsonschema:"Activity name. Create one activity per actual stop, reservation, meal, tour, or experience."`
	ActivityType            string         `json:"activity_type,omitempty" jsonschema:"Activity category slug. Use a built-in Activity category slug or a visible custom category slug returned by tripsy_categories_list. Custom category slugs are only valid on Activity objects through activity_type. Use the most specific available slug; do not invent ad hoc values such as sightseeing."`
	StartsAt                string         `json:"starts_at,omitempty" jsonschema:"UTC ISO-8601 start timestamp for timed activities, for example 2026-06-03T09:00:00Z. Timed values are always UTC; MCP clients must convert this value to the activity timezone before displaying the local date/time."`
	EndsAt                  string         `json:"ends_at,omitempty" jsonschema:"UTC ISO-8601 end timestamp for timed activities, for example 2026-06-03T11:00:00Z. Timed values are always UTC; MCP clients must convert this value to the activity timezone before displaying the local date/time."`
	Timezone                string         `json:"timezone,omitempty" jsonschema:"Local IANA timezone for the activity location, such as Europe/Rome. MCP clients must use this timezone to convert UTC starts_at/ends_at values before displaying the activity date/time."`
	Address                 string         `json:"address,omitempty" jsonschema:"Full address for map-ready location activities."`
	Latitude                *float64       `json:"latitude" jsonschema:"Required latitude for the activity location. Activity creates are rejected unless both latitude and longitude are present so the Tripsy map is populated."`
	Longitude               *float64       `json:"longitude" jsonschema:"Required longitude for the activity location. Activity creates are rejected unless both latitude and longitude are present so the Tripsy map is populated."`
	Description             string         `json:"description,omitempty" jsonschema:"Optional activity description."`
	Notes                   string         `json:"notes,omitempty" jsonschema:"Optional notes."`
	Website                 string         `json:"website,omitempty" jsonschema:"Optional website URL."`
	ProviderReservationCode string         `json:"provider_reservation_code,omitempty" jsonschema:"Provider-issued reservation, confirmation, or booking code for this activity, such as a tour confirmation number or restaurant booking code."`
	Price                   *float64       `json:"price,omitempty" jsonschema:"Optional price."`
	Currency                string         `json:"currency,omitempty" jsonschema:"ISO currency code for price, such as EUR or USD."`
}

type hostingCreateInput struct {
	TripID                  string         `json:"trip_id" jsonschema:"Tripsy trip id."`
	Data                    map[string]any `json:"data,omitempty" jsonschema:"Optional raw hosting fields. Prefer the typed top-level fields when possible; values here are merged first."`
	Name                    string         `json:"name,omitempty" jsonschema:"Hotel or lodging name. Use hostings for lodging rather than activities."`
	StartsAt                string         `json:"starts_at,omitempty" jsonschema:"UTC ISO-8601 check-in timestamp when known, for example 2026-06-01T14:00:00Z. Timed values are always UTC; MCP clients must convert this value to the lodging timezone before displaying the local date/time."`
	EndsAt                  string         `json:"ends_at,omitempty" jsonschema:"UTC ISO-8601 check-out timestamp when known, for example 2026-06-05T11:00:00Z. Timed values are always UTC; MCP clients must convert this value to the lodging timezone before displaying the local date/time."`
	Timezone                string         `json:"timezone,omitempty" jsonschema:"Local IANA timezone for the lodging location, such as Europe/Rome. MCP clients must use this timezone to convert UTC starts_at/ends_at values before displaying the lodging date/time."`
	Address                 string         `json:"address,omitempty" jsonschema:"Full lodging address for map display."`
	Latitude                *float64       `json:"latitude,omitempty" jsonschema:"Lodging latitude for map display."`
	Longitude               *float64       `json:"longitude,omitempty" jsonschema:"Lodging longitude for map display."`
	Description             string         `json:"description,omitempty" jsonschema:"Optional lodging description."`
	RoomType                string         `json:"room_type,omitempty" jsonschema:"Optional room type."`
	RoomNumber              string         `json:"room_number,omitempty" jsonschema:"Optional room number."`
	Website                 string         `json:"website,omitempty" jsonschema:"Optional website URL."`
	ProviderReservationCode string         `json:"provider_reservation_code,omitempty" jsonschema:"Provider-issued reservation, confirmation, or booking code for this lodging, such as a hotel confirmation number."`
	Price                   *float64       `json:"price,omitempty" jsonschema:"Optional price."`
	Currency                string         `json:"currency,omitempty" jsonschema:"ISO currency code for price, such as EUR or USD."`
}

type transportationCreateInput struct {
	TripID                  string         `json:"trip_id" jsonschema:"Tripsy trip id."`
	Data                    map[string]any `json:"data,omitempty" jsonschema:"Optional raw transportation fields. Prefer the typed top-level fields when possible; values here are merged first."`
	Name                    string         `json:"name,omitempty" jsonschema:"Transportation segment name. For flights, omit name unless the user provided one."`
	TransportationType      string         `json:"transportation_type,omitempty" jsonschema:"Supported transportation type slug. For flights, use airplane. For transfer activities, use transfer."`
	DepartureDescription    string         `json:"departure_description,omitempty" jsonschema:"Departure location name or description. For flights, use the departure airport IATA code such as JFK or FCO. For transfers, include the real place name."`
	DepartureAt             string         `json:"departure_at,omitempty" jsonschema:"UTC ISO-8601 departure timestamp when known. Timed values are always UTC; MCP clients must convert this value to departure_timezone before displaying the local departure date/time."`
	DepartureTimezone       string         `json:"departure_timezone,omitempty" jsonschema:"Departure location IANA timezone. MCP clients must use this timezone to convert UTC departure_at before displaying the local departure date/time."`
	DepartureAddress        string         `json:"departure_address,omitempty" jsonschema:"Full departure address. Required for transfer activities when known."`
	DepartureLatitude       *float64       `json:"departure_latitude,omitempty" jsonschema:"Departure latitude. Required for flight airports and transfer activities when known."`
	DepartureLongitude      *float64       `json:"departure_longitude,omitempty" jsonschema:"Departure longitude. Required for flight airports and transfer activities when known."`
	ArrivalDescription      string         `json:"arrival_description,omitempty" jsonschema:"Arrival location name or description. For flights, use the arrival airport IATA code such as JFK or FCO. For transfers, include the real place name."`
	ArrivalAt               string         `json:"arrival_at,omitempty" jsonschema:"UTC ISO-8601 arrival timestamp when known. Timed values are always UTC; MCP clients must convert this value to arrival_timezone before displaying the local arrival date/time."`
	ArrivalTimezone         string         `json:"arrival_timezone,omitempty" jsonschema:"Arrival location IANA timezone. MCP clients must use this timezone to convert UTC arrival_at before displaying the local arrival date/time."`
	ArrivalAddress          string         `json:"arrival_address,omitempty" jsonschema:"Full arrival address. Required for transfer activities when known."`
	ArrivalLatitude         *float64       `json:"arrival_latitude,omitempty" jsonschema:"Arrival latitude. Required for flight airports and transfer activities when known."`
	ArrivalLongitude        *float64       `json:"arrival_longitude,omitempty" jsonschema:"Arrival longitude. Required for flight airports and transfer activities when known."`
	Description             string         `json:"description,omitempty" jsonschema:"Optional transportation description."`
	Notes                   string         `json:"notes,omitempty" jsonschema:"Optional notes."`
	Company                 string         `json:"company,omitempty" jsonschema:"Carrier, operator, or transfer company."`
	TransportNumber         string         `json:"transport_number,omitempty" jsonschema:"Flight, train, bus, or service number. Use provider_reservation_code for booking references."`
	VehicleDescription      string         `json:"vehicle_description,omitempty" jsonschema:"Vehicle description for cars, transfers, and roadtrips."`
	ProviderReservationCode string         `json:"provider_reservation_code,omitempty" jsonschema:"Provider-issued reservation, confirmation, or booking code for this transportation segment. Use this for booking/confirmation codes; use transport_number for the flight, train, bus, or service number."`
	Price                   *float64       `json:"price,omitempty" jsonschema:"Optional price."`
	Currency                string         `json:"currency,omitempty" jsonschema:"ISO currency code for price, such as EUR or USD."`
}

type idInput struct {
	ID string `json:"id" jsonschema:"Tripsy resource id."`
}

type tripIDInput struct {
	TripID string `json:"trip_id" jsonschema:"Tripsy trip id."`
}

type listInput struct {
	Fields        []string `json:"fields,omitempty" jsonschema:"Optional response field allow-list. Sent as the API fields query parameter. For trip lists, owner, guests, has_dates, starts_at, and ends_at are always included so clients can filter current-user is_travelling/following status and interpret undated trips correctly."`
	FieldsExclude []string `json:"fields_exclude,omitempty" jsonschema:"Optional response field deny-list. Sent as the API fields! query parameter."`
	UpdatedSince  string   `json:"updated_since,omitempty" jsonschema:"Optional ISO-8601 timestamp for incremental list filtering."`
	Deleted       bool     `json:"deleted,omitempty" jsonschema:"When true, list deleted records where the endpoint supports it; useful when a recoverable delete needs to be inspected or undone."`
}

type tripListInput struct {
	listInput
	SummaryOnly bool `json:"summary_only,omitempty" jsonschema:"Use true to browse trip IDs, names, timezones, has_dates and dates without owner or guest details. Omits dates when has_dates is false. Incompatible with fields, fields_exclude and deleted=true."`
}

type tripUpdateInput struct {
	ID   string         `json:"id" jsonschema:"Tripsy trip id."`
	Data map[string]any `json:"data" jsonschema:"Object of trip fields to update."`
}

type subresourceListInput struct {
	TripID             string   `json:"trip_id" jsonschema:"Tripsy trip id."`
	Fields             []string `json:"fields,omitempty" jsonschema:"Optional response field allow-list. Sent as the API fields query parameter."`
	FieldsExclude      []string `json:"fields_exclude,omitempty" jsonschema:"Optional response field deny-list. Sent as the API fields! query parameter."`
	UpdatedSince       string   `json:"updated_since,omitempty" jsonschema:"Optional ISO-8601 timestamp for incremental list filtering."`
	Deleted            bool     `json:"deleted,omitempty" jsonschema:"When true, list deleted records where the endpoint supports it; useful when a recoverable delete needs to be inspected or undone."`
	ActivityType       string   `json:"activity_type,omitempty" jsonschema:"Optional activity category slug filter. Only used by activities."`
	TransportationType string   `json:"transportation_type,omitempty" jsonschema:"Optional transportation type slug filter. Only used by transportations."`
}

type tripResourceIDInput struct {
	TripID string `json:"trip_id" jsonschema:"Tripsy trip id."`
	ID     string `json:"id" jsonschema:"Tripsy subresource id."`
}

type tripResourceDataInput struct {
	TripID string         `json:"trip_id" jsonschema:"Tripsy trip id."`
	Data   map[string]any `json:"data" jsonschema:"Object of resource fields to create."`
}

type tripResourceUpdateInput struct {
	TripID string         `json:"trip_id" jsonschema:"Tripsy trip id."`
	ID     string         `json:"id" jsonschema:"Tripsy subresource id."`
	Data   map[string]any `json:"data" jsonschema:"Object of resource fields to update."`
}

type rawRequestInput struct {
	Method string            `json:"method" jsonschema:"HTTP method such as GET, POST, PATCH, or DELETE."`
	Path   string            `json:"path" jsonschema:"Tripsy API path such as /v1/me or /v1/trips. Supply query parameters separately in query."`
	Query  map[string]string `json:"query,omitempty" jsonschema:"Optional query parameters."`
	Data   map[string]any    `json:"data,omitempty" jsonschema:"Optional JSON object request body."`
}

type resourceSpec struct {
	Prefix         string
	Title          string
	PluralTitle    string
	ListPath       string
	DetailPath     string
	ReadListPath   string
	ReadDetailPath string
	FilterName     string
	FilterParam    string
	FilterHint     string

	Description  string
	CreateAdvice string
	ExcludeData  bool
	SkipCreate   bool
}

type itineraryGuidanceInput struct{}

func (s *service) status(ctx context.Context, req *mcp.CallToolRequest, in statusInput) (*mcp.CallToolResult, any, error) {
	client := s.clientForRequest(req)
	data := map[string]any{
		"api_base":     client.BaseURL,
		"auth_backend": s.store.AuthBackendName(),
		"has_token":    strings.TrimSpace(client.Token) != "",
		"remote_token": req != nil && req.Extra != nil && req.Extra.TokenInfo != nil,
	}
	remote := req != nil && req.Extra != nil && (req.Extra.Header != nil || req.Extra.TokenInfo != nil)
	if !remote {
		data["config_dir"] = s.store.Dir
		data["credentials_path"] = s.store.CredentialsPath()
	}
	if strings.TrimSpace(client.Token) != "" {
		ctx, cancel := readContext(ctx)
		defer cancel()
		resp, err := client.Request(ctx, "GET", "/v1/me", nil, nil)
		if err != nil {
			data["api_check"] = "failed"
		} else {
			data["api_check"] = "ok"
			if in.Verbose {
				data["me"] = resp.Data
			}
		}
	}
	return nil, map[string]any{"summary": "Tripsy MCP status", "data": data}, nil
}

func (s *service) rawRequest(ctx context.Context, req *mcp.CallToolRequest, in rawRequestInput) (*mcp.CallToolResult, any, error) {
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		return nil, nil, clientError("method is required")
	}
	switch method {
	case "GET", "POST", "PATCH", "PUT", "DELETE":
	default:
		return nil, nil, clientError(fmt.Sprintf("unsupported method %q; expected GET, POST, PATCH, PUT, or DELETE", method))
	}
	rawPath := strings.TrimSpace(in.Path)
	if rawPath == "" {
		return nil, nil, clientError("path is required")
	}
	if !strings.HasPrefix(rawPath, "/") || strings.HasPrefix(rawPath, "//") {
		return nil, nil, clientError("path must be a Tripsy API path beginning with /")
	}
	if strings.ContainsAny(rawPath, "?#") {
		return nil, nil, clientError("path cannot include a query or fragment; supply query parameters in query")
	}
	route, err := url.ParseRequestURI(rawPath)
	if err != nil || strings.ContainsAny(route.Path, "\\%?#") || strings.Count(route.Path, "/") != strings.Count(rawPath, "/") {
		return nil, nil, clientError("invalid or ambiguous Tripsy API path")
	}
	if err := allowRawRequestPath(method, route.Path); err != nil {
		return nil, nil, err
	}
	// Regenerate the wire path from the decoded path checked above.
	route.RawPath = ""
	query := url.Values{}
	for key, value := range in.Query {
		query.Set(key, value)
	}
	var body any
	if len(in.Data) > 0 {
		body = in.Data
	}
	return toolOutput(s.do(ctx, req, method, route.EscapedPath(), query, body, "Raw Tripsy API response"))
}

func (s *service) itineraryGuidance(context.Context, *mcp.CallToolRequest, itineraryGuidanceInput) (*mcp.CallToolResult, any, error) {
	rules := []string{
		"Create the trip first with name, timezone, starts_at, ends_at, and cover_image_url when planning dated travel.",
		"For leisure or destination trips, choose a destination-specific direct Unsplash image URL for cover_image_url.",
		"cover_image_url must be a real direct Unsplash CDN URL copied from an image result, in the form https://images.unsplash.com/photo-1562869929-bda0650edb1f?ixid=...&ixlib=rb-4.1.0.",
		"The images.unsplash.com path must be photo-<numeric timestamp>-<asset hash>; never use unsplash.com/photos/... pages or short IDs such as https://images.unsplash.com/photo-nWdsya5_Yms.",
		"The MCP server validates cover_image_url shape. If the client also has external URL access, check that the image URL is reachable and does not return a 404 before saving it.",
		"Create one Tripsy item per actual stop, reservation, meal, tour, lodging, or transportation segment.",
		"Use activities for stops, meals, tours, events, and experiences; choose the most specific built-in activity_type slug or a visible custom category slug. Activity creation requires latitude and longitude so the Tripsy map is populated. Custom category slugs are only valid on Activity objects through activity_type.",
		"Use provider_reservation_code on activities, hostings, and transportations for the provider-issued reservation, confirmation, or booking code. For transportations, keep transport_number for the flight, train, bus, or service number.",
		"When displaying activities, convert UTC starts_at/ends_at into the activity timezone before formatting the local date/time, and resolve activity_type against built-in categories first; if the slug is not built in, fetch visible custom categories with tripsy_categories_list and use the matching custom category metadata so the correct activity category name, icon, and color are shown.",
		"Use hostings for hotels and lodging, with address, latitude, and longitude when known. When displaying hostings, convert UTC starts_at/ends_at into the lodging timezone before formatting the local date/time.",
		"Use transportations for point-to-point movement.",
		transportationCategoryHint,
		"For flights, create a transportation with transportation_type airplane, set departure_description and arrival_description to the airport IATA codes, include the airports' departure/arrival latitudes and longitudes, and omit name unless the user provided one.",
		"For transfer activities, create a transportation with transportation_type transfer and fill departure and arrival name/description, address, latitude, and longitude.",
		"Use exact UTC ISO-8601 timestamps for every timed value and set the relevant local timezone so display clients can convert UTC values into the correct local date/time for the item's location.",
		"When displaying transportations, convert departure_at with departure_timezone and arrival_at with arrival_timezone; never apply a single timezone to both endpoints unless those two fields explicitly match.",
		"Add required latitude and longitude for every activity, and add address when known. Add address, latitude, and longitude for map-relevant hostings and transportation endpoints.",
		"Delete tools may be executed when requested; Tripsy delete operations are recoverable if they need to be undone.",
	}
	doNot := []string{
		"Do not use unsplash.com/photos/... as cover_image_url.",
		"Do not invent or transform Unsplash photo IDs into images.unsplash.com URLs; copy the real numeric photo asset URL.",
		"Do not save malformed cover_image_url values. Check for 404 only when the client has external URL access.",
		"Do not create one activity named Day 1 itinerary or similar that contains multiple stops.",
		"Do not put hotels or lodging into activities.",
		"Do not put transfers into activities.",
		"Do not omit coordinates when a location is known.",
		"Do not treat an unknown activity_type as invalid until checking whether it is a visible custom category. Do not invent ad hoc values such as sightseeing.",
	}
	example := map[string]any{
		"trip": map[string]any{
			"name":            "Rome",
			"timezone":        "Europe/Rome",
			"starts_at":       "2026-06-01",
			"ends_at":         "2026-06-05",
			"cover_image_url": "https://images.unsplash.com/photo-1529260830199-42c24126f198?ixlib=rb-4.1.0",
		},
		"hosting": map[string]any{
			"name":                      "Hotel Eden",
			"starts_at":                 "2026-06-01T14:00:00Z",
			"ends_at":                   "2026-06-05T11:00:00Z",
			"timezone":                  "Europe/Rome",
			"address":                   "Via Ludovisi 49, 00187 Rome, Italy",
			"latitude":                  41.9081,
			"longitude":                 12.4882,
			"provider_reservation_code": "HTL-123456",
		},
		"activity": map[string]any{
			"name":                      "Colosseum Tour",
			"activity_type":             "tour",
			"starts_at":                 "2026-06-03T09:00:00Z",
			"ends_at":                   "2026-06-03T11:00:00Z",
			"timezone":                  "Europe/Rome",
			"address":                   "Piazza del Colosseo, 1, 00184 Rome, Italy",
			"latitude":                  41.8902,
			"longitude":                 12.4922,
			"provider_reservation_code": "TOUR-987654",
		},
		"transfer": map[string]any{
			"name":                      "Transfer to Hotel Eden",
			"transportation_type":       "transfer",
			"departure_description":     "Rome Fiumicino Airport",
			"departure_address":         "Via dell'Aeroporto di Fiumicino, 00054 Fiumicino RM, Italy",
			"departure_latitude":        41.8003,
			"departure_longitude":       12.2389,
			"arrival_description":       "Hotel Eden",
			"arrival_address":           "Via Ludovisi 49, 00187 Rome, Italy",
			"arrival_latitude":          41.9081,
			"arrival_longitude":         12.4882,
			"provider_reservation_code": "CAR-246810",
		},
	}
	data := map[string]any{
		"rules":           rules,
		"do_not":          doNot,
		"example_payload": example,
	}
	return nil, map[string]any{"summary": "Tripsy itinerary guidance", "data": data}, nil
}

func allowRawRequestPath(method, apiPath string) error {
	cleaned := path.Clean(apiPath)
	if apiPath != cleaned && apiPath != cleaned+"/" {
		return clientError("path cannot contain empty or relative segments")
	}
	if cleaned == "/v1/automation/emails" || strings.HasPrefix(cleaned, "/v1/automation/emails/") {
		return clientError("inbox endpoints must use the dedicated tripsy_inbox_list, tripsy_inbox_show, tripsy_inbox_update, or tripsy_inbox_delete tools")
	}
	if strings.HasPrefix(cleaned, "/v2/trip/") && strings.Contains(cleaned, "/emails") {
		return clientError("attached email endpoints must use tripsy_emails_list or tripsy_emails_show")
	}
	blocked := map[string]string{
		"/v1/emails":          "email",
		"/v1/documents":       "document",
		"/v1/storage/uploads": "upload",
	}
	for prefix, name := range blocked {
		if cleaned == prefix || strings.HasPrefix(cleaned, prefix+"/") {
			return clientError(fmt.Sprintf("%s endpoints must use dedicated typed tools", name))
		}
	}
	if strings.Contains(cleaned, "/documents") {
		return clientError("document endpoints must use the dedicated tripsy_documents tools")
	}
	if method == "POST" && isActivityCollectionPath(cleaned) {
		return clientError("activity creates must use tripsy_activities_create so required latitude and longitude validation is applied")
	}
	return nil
}

func isActivityCollectionPath(apiPath string) bool {
	parts := strings.Split(strings.Trim(apiPath, "/"), "/")
	return len(parts) == 4 && parts[0] == "v1" && parts[1] == "trip" && parts[3] == "activities"
}

func (s *service) meShow(ctx context.Context, req *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
	return toolOutput(s.do(ctx, req, "GET", "/v1/me", nil, nil, "Current user"))
}

func (s *service) meUpdate(ctx context.Context, req *mcp.CallToolRequest, in dataInput) (*mcp.CallToolResult, any, error) {
	if len(in.Data) == 0 {
		return nil, nil, errDataRequired
	}
	return toolOutput(s.do(ctx, req, "PATCH", "/v1/me", nil, in.Data, "Current user updated"))
}

func (s *service) categoriesList(ctx context.Context, req *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, any, error) {
	return toolOutput(s.doAllPages(ctx, req, "GET", "/v1/categories", listQuery(in), nil, "Categories"))
}

func (s *service) categoryShow(ctx context.Context, req *mcp.CallToolRequest, in idInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, errIDRequired
	}
	return toolOutput(s.do(ctx, req, "GET", "/v1/categories/"+apiPathSegment(in.ID), nil, nil, "Category "+in.ID))
}

func (s *service) categoryCreate(ctx context.Context, req *mcp.CallToolRequest, in customCategoryCreateInput) (*mcp.CallToolResult, any, error) {
	payload := customCategoryCreatePayload(in)
	if len(payload) == 0 {
		return nil, nil, errDataRequired
	}
	resp, err := s.request(ctx, req, http.MethodPost, "/v1/categories", nil, payload)
	if err != nil {
		return nil, nil, err
	}
	summary := "Category created"
	if resp.StatusCode == http.StatusOK && resp.Data == nil {
		summary = "Category already exists"
	}
	return nil, envelope(resp, summary), nil
}

func (s *service) categoryUpdate(ctx context.Context, req *mcp.CallToolRequest, in customCategoryUpdateInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, errIDRequired
	}
	payload := customCategoryUpdatePayload(in)
	if len(payload) == 0 {
		return nil, nil, errDataRequired
	}
	return toolOutput(s.do(ctx, req, "PATCH", "/v1/categories/"+apiPathSegment(in.ID), nil, payload, "Category updated"))
}

func (s *service) categoryDelete(ctx context.Context, req *mcp.CallToolRequest, in idInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, errIDRequired
	}
	return toolOutput(s.do(ctx, req, "DELETE", "/v1/categories/"+apiPathSegment(in.ID), nil, nil, "Category deleted"))
}

func (s *service) tripsIndex(ctx context.Context, req *mcp.CallToolRequest, in tripIndexInput) (*mcp.CallToolResult, any, error) {
	result, err := s.doAllPages(ctx, req, http.MethodGet, "/v2/trips/", api.TripIndexQuery(in.IncludeDates), nil, "Trip IDs and names, including followed trips")
	if err != nil {
		return nil, nil, err
	}
	index, err := api.TripIndex(result["data"], in.IncludeDates)
	if err != nil {
		return nil, nil, err
	}
	result["data"] = index
	return toolOutput(result, nil)
}

func (s *service) tripsList(ctx context.Context, req *mcp.CallToolRequest, in tripListInput) (*mcp.CallToolResult, any, error) {
	return s.filteredTripsList(ctx, req, in, true, "Trips. "+tripTravellingAndDateHint)
}

func (s *service) tripsFollowingList(ctx context.Context, req *mcp.CallToolRequest, in tripListInput) (*mcp.CallToolResult, any, error) {
	return s.filteredTripsList(ctx, req, in, false, "Following trips. "+tripFollowingAndDateHint)
}

func (s *service) filteredTripsList(ctx context.Context, req *mcp.CallToolRequest, in tripListInput, travelling bool, summary string) (*mcp.CallToolResult, any, error) {
	if in.SummaryOnly {
		if in.Deleted || len(in.Fields) > 0 || len(in.FieldsExclude) > 0 {
			return nil, nil, clientError("summary_only cannot be combined with deleted=true, fields or fields_exclude")
		}
		// TripListQuery adds the owner, guests and authoritative date fields.
		in.Fields = []string{"id", "name", "timezone"}
	}
	if in.Deleted {
		return toolOutput(s.doAllPages(ctx, req, "GET", "/v2/trips/", tripListQuery(in.listInput), nil, "All deleted trip IDs, regardless of travel status"))
	}
	client := s.clientForRequest(req)
	if err := requireToken(client); err != nil {
		return nil, nil, err
	}
	ctx, cancel := readContext(ctx)
	defer cancel()
	currentUserID, err := currentAccountID(ctx, req, client)
	if err != nil {
		return nil, nil, err
	}
	resp, err := client.RequestAllPages(ctx, "GET", "/v2/trips/", tripListQuery(in.listInput), nil)
	if err != nil {
		return nil, nil, err
	}
	if in.SummaryOnly {
		if err := validateTripMemberships(resp.Data, currentUserID); err != nil {
			return nil, nil, err
		}
	}
	api.FilterTripList(resp.Data, currentUserID, travelling)
	if in.SummaryOnly {
		resp.Data, err = tripSummaries(resp.Data)
		if err != nil {
			return nil, nil, err
		}
		summary = "Travelling trip summaries"
		if !travelling {
			summary = "Following trip summaries"
		}
	}
	return toolOutput(envelope(resp, summary), nil)
}

func (s *service) tripShow(ctx context.Context, req *mcp.CallToolRequest, in idInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, errIDRequired
	}
	return toolOutput(s.do(ctx, req, "GET", "/v1/trips/"+apiPathSegment(in.ID), api.TripDataQuery(nil), nil, "Trip "+in.ID))
}

func (s *service) tripCreate(ctx context.Context, req *mcp.CallToolRequest, in tripCreateInput) (*mcp.CallToolResult, any, error) {
	payload := tripCreatePayload(in)
	if len(payload) == 0 {
		return nil, nil, errDataRequired
	}
	if err := validateCoverImageURL(payload); err != nil {
		return nil, nil, err
	}
	return toolOutput(s.do(ctx, req, "POST", "/v1/trips", api.TripDataQuery(nil), payload, "Trip created"))
}

func (s *service) tripUpdate(ctx context.Context, req *mcp.CallToolRequest, in tripUpdateInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, errIDRequired
	}
	if len(in.Data) == 0 {
		return nil, nil, errDataRequired
	}
	if err := validateCoverImageURL(in.Data); err != nil {
		return nil, nil, err
	}
	return toolOutput(s.do(ctx, req, "PATCH", "/v1/trips/"+apiPathSegment(in.ID), api.TripDataQuery(nil), in.Data, "Trip updated"))
}

func (s *service) tripDelete(ctx context.Context, req *mcp.CallToolRequest, in idInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, errIDRequired
	}
	return toolOutput(s.do(ctx, req, "DELETE", "/v1/trips/"+apiPathSegment(in.ID), api.TripDataQuery(nil), nil, "Trip deleted"))
}

func (s *service) activityCreate(ctx context.Context, req *mcp.CallToolRequest, in activityCreateInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.TripID) == "" {
		return nil, nil, errTripIDRequired
	}
	payload := activityCreatePayload(in)
	if len(payload) == 0 {
		return nil, nil, errDataRequired
	}
	if err := requireActivityCoordinates(payload); err != nil {
		return nil, nil, err
	}
	return toolOutput(s.do(ctx, req, "POST", "/v1/trip/"+apiPathSegment(in.TripID)+"/activities", api.TripDataQuery(nil), payload, "Activity created"))
}

func (s *service) hostingCreate(ctx context.Context, req *mcp.CallToolRequest, in hostingCreateInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.TripID) == "" {
		return nil, nil, errTripIDRequired
	}
	payload := hostingCreatePayload(in)
	if len(payload) == 0 {
		return nil, nil, errDataRequired
	}
	return toolOutput(s.do(ctx, req, "POST", "/v1/trip/"+apiPathSegment(in.TripID)+"/hostings", api.TripDataQuery(nil), payload, "Hosting created"))
}

func (s *service) transportationCreate(ctx context.Context, req *mcp.CallToolRequest, in transportationCreateInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.TripID) == "" {
		return nil, nil, errTripIDRequired
	}
	payload := transportationCreatePayload(in)
	if len(payload) == 0 {
		return nil, nil, errDataRequired
	}
	return toolOutput(s.do(ctx, req, "POST", "/v1/trip/"+apiPathSegment(in.TripID)+"/transportations", api.TripDataQuery(nil), payload, "Transportation created"))
}

func tripCreatePayload(in tripCreateInput) map[string]any {
	payload := cloneData(in.Data)
	setString(payload, "name", in.Name)
	setString(payload, "timezone", in.Timezone)
	setString(payload, "description", in.Description)
	setString(payload, "starts_at", in.StartsAt)
	setString(payload, "ends_at", in.EndsAt)
	setString(payload, "cover_image_url", in.CoverImageURL)
	setBool(payload, "has_dates", in.HasDates)
	if in.NumberOfDays != nil {
		payload["number_of_days"] = int(*in.NumberOfDays)
	}
	setBool(payload, "hidden", in.Hidden)
	return payload
}

func validateCoverImageURL(payload map[string]any) error {
	value, ok := payload["cover_image_url"]
	if !ok || value == nil {
		return nil
	}
	raw, ok := value.(string)
	if !ok {
		return clientError(fmt.Sprintf("cover_image_url must be a string. %s", coverimage.DirectUnsplashGuidance))
	}
	if err := coverimage.ValidateDirectUnsplashURL(raw); err != nil {
		return clientError(err.Error())
	}
	return nil
}

func requireActivityCoordinates(payload map[string]any) error {
	if err := api.ValidateActivityCoordinates(payload); err != nil {
		return clientError(err.Error())
	}
	return nil
}

func activityCreatePayload(in activityCreateInput) map[string]any {
	payload := cloneData(in.Data)
	setString(payload, "name", in.Name)
	setString(payload, "activity_type", in.ActivityType)
	setString(payload, "starts_at", in.StartsAt)
	setString(payload, "ends_at", in.EndsAt)
	setString(payload, "timezone", in.Timezone)
	setString(payload, "address", in.Address)
	setFloat(payload, "latitude", in.Latitude)
	setFloat(payload, "longitude", in.Longitude)
	setString(payload, "description", in.Description)
	setString(payload, "notes", in.Notes)
	setString(payload, "website", in.Website)
	setString(payload, "provider_reservation_code", in.ProviderReservationCode)
	setFloat(payload, "price", in.Price)
	setString(payload, "currency", in.Currency)
	return payload
}

func hostingCreatePayload(in hostingCreateInput) map[string]any {
	payload := cloneData(in.Data)
	setString(payload, "name", in.Name)
	setString(payload, "starts_at", in.StartsAt)
	setString(payload, "ends_at", in.EndsAt)
	setString(payload, "timezone", in.Timezone)
	setString(payload, "address", in.Address)
	setFloat(payload, "latitude", in.Latitude)
	setFloat(payload, "longitude", in.Longitude)
	setString(payload, "description", in.Description)
	setString(payload, "room_type", in.RoomType)
	setString(payload, "room_number", in.RoomNumber)
	setString(payload, "website", in.Website)
	setString(payload, "provider_reservation_code", in.ProviderReservationCode)
	setFloat(payload, "price", in.Price)
	setString(payload, "currency", in.Currency)
	return payload
}

func transportationCreatePayload(in transportationCreateInput) map[string]any {
	payload := cloneData(in.Data)
	setString(payload, "name", in.Name)
	setString(payload, "transportation_type", in.TransportationType)
	setString(payload, "departure_description", in.DepartureDescription)
	setString(payload, "departure_at", in.DepartureAt)
	setString(payload, "departure_timezone", in.DepartureTimezone)
	setString(payload, "departure_address", in.DepartureAddress)
	setFloat(payload, "departure_latitude", in.DepartureLatitude)
	setFloat(payload, "departure_longitude", in.DepartureLongitude)
	setString(payload, "arrival_description", in.ArrivalDescription)
	setString(payload, "arrival_at", in.ArrivalAt)
	setString(payload, "arrival_timezone", in.ArrivalTimezone)
	setString(payload, "arrival_address", in.ArrivalAddress)
	setFloat(payload, "arrival_latitude", in.ArrivalLatitude)
	setFloat(payload, "arrival_longitude", in.ArrivalLongitude)
	setString(payload, "description", in.Description)
	setString(payload, "notes", in.Notes)
	setString(payload, "company", in.Company)
	setString(payload, "transport_number", in.TransportNumber)
	setString(payload, "vehicle_description", in.VehicleDescription)
	setString(payload, "provider_reservation_code", in.ProviderReservationCode)
	setFloat(payload, "price", in.Price)
	setString(payload, "currency", in.Currency)
	return payload
}

func customCategoryCreatePayload(in customCategoryCreateInput) map[string]any {
	payload := cloneData(in.Data)
	setString(payload, "name", in.Name)
	setString(payload, "slug", in.Slug)
	setString(payload, "icon_name", in.IconName)
	setString(payload, "color", in.Color)
	return payload
}

func customCategoryUpdatePayload(in customCategoryUpdateInput) map[string]any {
	payload := cloneData(in.Data)
	setString(payload, "name", in.Name)
	setString(payload, "slug", in.Slug)
	setString(payload, "icon_name", in.IconName)
	setString(payload, "color", in.Color)
	return payload
}

func cloneData(data map[string]any) map[string]any {
	payload := make(map[string]any, len(data))
	for key, value := range data {
		payload[key] = value
	}
	return payload
}

func setString(payload map[string]any, key, value string) {
	if strings.TrimSpace(value) != "" {
		payload[key] = value
	}
}

func setFloat(payload map[string]any, key string, value *float64) {
	if value != nil {
		payload[key] = *value
	}
}

func setBool(payload map[string]any, key string, value *bool) {
	if value != nil {
		payload[key] = *value
	}
}

func (s *service) registerResource(server *mcp.Server, spec resourceSpec) {
	pluralTitle := firstNonEmpty(spec.PluralTitle, spec.Title+"s")
	filterText := ""
	if spec.FilterHint != "" {
		filterText = " " + spec.FilterHint
	}
	list := func(ctx context.Context, req *mcp.CallToolRequest, in subresourceListInput) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.TripID) == "" {
			return nil, nil, errTripIDRequired
		}
		query := subresourceListQuery(in)
		if spec.FilterParam != "" {
			switch spec.FilterName {
			case "activity_type":
				if in.ActivityType != "" {
					query.Set(spec.FilterParam, in.ActivityType)
				}
			case "transportation_type":
				if in.TransportationType != "" {
					query.Set(spec.FilterParam, in.TransportationType)
				}
			}
		}
		return toolOutput(s.doAllPages(ctx, req, "GET", spec.formatReadListPath(apiPathSegment(in.TripID)), spec.readResponseQuery(query), nil, pluralTitle))
	}
	name := toolName("tripsy", spec.Prefix, "list")
	description := spec.Description + " Supports common list filters." + filterText
	if spec.Prefix == "activities" {
		addTool(server, name, "List "+pluralTitle, description, readOnly(), func(ctx context.Context, req *mcp.CallToolRequest, in activityListInput) (*mcp.CallToolResult, any, error) {
			if in.StartsOn == "" {
				return list(ctx, req, in.subresourceListInput)
			}
			return s.activitiesStartingOn(ctx, req, spec, in)
		})
	} else {
		addTool(server, name, "List "+pluralTitle, description, readOnly(), list)
	}
	addTool(server, toolName("tripsy", spec.Prefix, "show"), "Show "+spec.Title, "Fetch one Tripsy "+strings.ToLower(spec.Title)+" by id.", readOnly(), func(ctx context.Context, req *mcp.CallToolRequest, in tripResourceIDInput) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.TripID) == "" {
			return nil, nil, errTripIDRequired
		}
		if strings.TrimSpace(in.ID) == "" {
			return nil, nil, errIDRequired
		}
		return toolOutput(s.do(ctx, req, "GET", spec.formatReadDetailPath(apiPathSegment(in.TripID), apiPathSegment(in.ID)), spec.readResponseQuery(nil), nil, spec.Title+" "+in.ID))
	})
	if !spec.SkipCreate {
		addTool(server, toolName("tripsy", spec.Prefix, "create"), "Create "+spec.Title, "Create a Tripsy "+strings.ToLower(spec.Title)+". "+spec.CreateAdvice, additive(), func(ctx context.Context, req *mcp.CallToolRequest, in tripResourceDataInput) (*mcp.CallToolResult, any, error) {
			if strings.TrimSpace(in.TripID) == "" {
				return nil, nil, errTripIDRequired
			}
			if len(in.Data) == 0 {
				return nil, nil, errDataRequired
			}
			return toolOutput(s.do(ctx, req, "POST", fmt.Sprintf(spec.ListPath, apiPathSegment(in.TripID)), spec.responseQuery(nil), in.Data, spec.Title+" created"))
		})
	}
	addTool(server, toolName("tripsy", spec.Prefix, "update"), "Update "+spec.Title, "Update a Tripsy "+strings.ToLower(spec.Title)+" by id."+filterText, idempotentWrite(), func(ctx context.Context, req *mcp.CallToolRequest, in tripResourceUpdateInput) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.TripID) == "" {
			return nil, nil, errTripIDRequired
		}
		if strings.TrimSpace(in.ID) == "" {
			return nil, nil, errIDRequired
		}
		if len(in.Data) == 0 {
			return nil, nil, errDataRequired
		}
		return toolOutput(s.do(ctx, req, "PATCH", fmt.Sprintf(spec.DetailPath, apiPathSegment(in.TripID), apiPathSegment(in.ID)), spec.responseQuery(nil), in.Data, spec.Title+" updated"))
	})
	addTool(server, toolName("tripsy", spec.Prefix, "delete"), "Delete "+spec.Title, "Delete a Tripsy "+strings.ToLower(spec.Title)+" by id.", destructive(), func(ctx context.Context, req *mcp.CallToolRequest, in tripResourceIDInput) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.TripID) == "" {
			return nil, nil, errTripIDRequired
		}
		if strings.TrimSpace(in.ID) == "" {
			return nil, nil, errIDRequired
		}
		return toolOutput(s.do(ctx, req, "DELETE", fmt.Sprintf(spec.DetailPath, apiPathSegment(in.TripID), apiPathSegment(in.ID)), spec.responseQuery(nil), nil, spec.Title+" deleted"))
	})
}

func (s *service) collaboratorsList(ctx context.Context, req *mcp.CallToolRequest, in tripIDInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.TripID) == "" {
		return nil, nil, errTripIDRequired
	}
	return toolOutput(s.doAllPages(ctx, req, "GET", "/v1/trip/"+apiPathSegment(in.TripID)+"/collaborators", nil, nil, "Collaborators"))
}

func apiPathSegment(value string) string {
	return url.PathEscape(strings.TrimSpace(value))
}

func listQuery(in listInput) url.Values {
	query := url.Values{}
	addListQuery(query, in.Fields, in.FieldsExclude, in.UpdatedSince, in.Deleted)
	return query
}

func tripListQuery(in listInput) url.Values {
	return api.TripListQuery(listQuery(in))
}

func subresourceListQuery(in subresourceListInput) url.Values {
	query := url.Values{}
	addListQuery(query, in.Fields, in.FieldsExclude, in.UpdatedSince, in.Deleted)
	return query
}

func addListQuery(query url.Values, fields, fieldsExclude []string, updatedSince string, deleted bool) {
	if deleted {
		query.Set("deleted", "true")
	}
	if updatedSince != "" {
		query.Set("updatedSince", updatedSince)
	}
	if len(fields) > 0 {
		query.Set("fields", api.JoinFields(fields))
	}
	api.ExcludeFields(query, fieldsExclude...)
}

func (spec resourceSpec) responseQuery(query url.Values) url.Values {
	if !spec.ExcludeData {
		return query
	}
	return api.TripDataQuery(query)
}

func (spec resourceSpec) readResponseQuery(query url.Values) url.Values {
	if spec.ReadListPath != "" || spec.ReadDetailPath != "" {
		return query
	}
	return spec.responseQuery(query)
}

func (spec resourceSpec) formatReadListPath(tripID string) string {
	path := firstNonEmpty(spec.ReadListPath, spec.ListPath)
	return fmt.Sprintf(path, tripID)
}

func (spec resourceSpec) formatReadDetailPath(tripID, id string) string {
	path := firstNonEmpty(spec.ReadDetailPath, spec.DetailPath)
	return fmt.Sprintf(path, tripID, id)
}

func valueString(item any, key string) string {
	object, ok := item.(map[string]any)
	if !ok {
		return ""
	}
	return scalarString(object[key])
}

func scalarString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case float64:
		return fmt.Sprintf("%.0f", typed)
	case float32:
		return fmt.Sprintf("%.0f", typed)
	case int:
		return fmt.Sprint(typed)
	case int64:
		return fmt.Sprint(typed)
	case int32:
		return fmt.Sprint(typed)
	case uint:
		return fmt.Sprint(typed)
	case uint64:
		return fmt.Sprint(typed)
	case uint32:
		return fmt.Sprint(typed)
	default:
		return strings.TrimSpace(fmt.Sprint(typed))
	}
}

func toolOutput(value any, err error) (*mcp.CallToolResult, any, error) {
	return nil, value, err
}
