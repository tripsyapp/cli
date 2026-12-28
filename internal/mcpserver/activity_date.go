package mcpserver

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type activityListInput struct {
	subresourceListInput
	StartsOn activityDate `json:"starts_on,omitempty" jsonschema:"Optional local YYYY-MM-DD. Return a compact schedule of timed and all-day activities starting on this date in each activity's timezone. Excludes unscheduled items and earlier starts. Combine only with trip_id and activity_type. Omit for the regular list."`
}

// An omitted date keeps the normal list. Reject explicit null or empty dates
// to avoid silently returning every activity.
type activityDate string

func (date *activityDate) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return clientError("starts_on requires a valid YYYY-MM-DD date")
	}
	day, err := time.Parse(time.DateOnly, text)
	if err != nil || day.Year() < 1 {
		return clientError("starts_on requires a valid YYYY-MM-DD date")
	}
	*date = activityDate(text)
	return nil
}

const errActivityDate clientError = "Cannot determine the activity schedule. Retry without starts_on to inspect the original timestamps and timezones."

func (s *service) activitiesStartingOn(ctx context.Context, req *mcp.CallToolRequest, spec resourceSpec, in activityListInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.TripID) == "" {
		return nil, nil, errTripIDRequired
	}
	if in.Deleted || in.UpdatedSince != "" || len(in.Fields) > 0 || len(in.FieldsExclude) > 0 || in.TransportationType != "" {
		return nil, nil, clientError("starts_on only supports trip_id and the optional activity_type filter")
	}
	query := url.Values{"fields": {"activity_type,all_day,ends_at,id,name,starts_at,timezone"}}
	if in.ActivityType != "" {
		query.Set(spec.FilterParam, in.ActivityType)
	}
	path := spec.formatReadListPath(apiPathSegment(in.TripID))
	result, err := s.doAllPages(ctx, req, "GET", path, query, nil, "Activities starting on "+string(in.StartsOn)+" in each activity's timezone")
	if err != nil {
		return nil, nil, err
	}
	result["data"], err = activitiesForDate(result["data"], string(in.StartsOn))
	if err != nil {
		return nil, nil, err
	}
	return toolOutput(result, nil)
}

// time.Parse also accepts one-digit hours, comma fractions and offsets of 24:00.
var activityTimestamp = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]([01]\d|2[0-3]):[0-5]\d)$`)

func parseActivityTime(value any) (time.Time, bool) {
	text, _ := value.(string)
	stamp, err := time.Parse(time.RFC3339, text)
	return stamp, err == nil && stamp.Year() > 0 && activityTimestamp.MatchString(text)
}

func activitiesForDate(data any, date string) (map[string]any, error) {
	root, _ := data.(map[string]any)
	rows, ok := root["results"].([]any)
	if !ok || root["next"] != nil || (root["count"] != nil && identityField(root, "count") != strconv.Itoa(len(rows))) {
		return nil, errActivityDate
	}
	matches := make([]map[string]any, 0)
	zones := map[string]*time.Location{}
	for _, row := range rows {
		item, _ := row.(map[string]any)
		raw, present := item["starts_at"]
		if !present {
			return nil, errActivityDate
		}
		// Unscheduled activities have an explicit null start.
		if raw == nil {
			continue
		}
		start, ok := parseActivityTime(raw)
		zone, _ := item["timezone"].(string)
		if !ok || zone == "" || zone == "Local" {
			return nil, errActivityDate
		}
		loc := zones[zone]
		if loc == nil {
			var err error
			loc, err = time.LoadLocation(zone)
			if err != nil {
				return nil, errActivityDate
			}
			zones[zone] = loc
		}
		if start.In(loc).Format(time.DateOnly) != date {
			continue
		}
		if item["ends_at"] != nil {
			if _, ok := parseActivityTime(item["ends_at"]); !ok {
				return nil, errActivityDate
			}
		}
		name, named := item["name"].(string)
		kind, _ := item["activity_type"].(string)
		allDay, valid := item["all_day"].(bool)
		if identityField(item, "id") == "" || kind == "" || !valid || (!named && item["name"] != nil) {
			return nil, errActivityDate
		}
		// A server ignoring the fields selector must not expand the result.
		compact := map[string]any{
			"id": item["id"], "activity_type": kind, "all_day": allDay,
			"starts_at": raw, "ends_at": item["ends_at"], "timezone": zone,
		}
		if named {
			compact["name"] = name
		}
		matches = append(matches, compact)
	}
	return map[string]any{"count": len(matches), "results": matches}, nil
}
