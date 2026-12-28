package api

import (
	"net/url"
	"slices"
	"strings"
	"time"
)

// JoinFields normalizes comma-separated field groups into a sorted, unique list.
func JoinFields(fields []string) string {
	normalized := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for _, field := range fields {
		for part := range strings.SplitSeq(field, ",") {
			part = strings.TrimSpace(part)
			if part != "" && !seen[part] {
				seen[part] = true
				normalized = append(normalized, part)
			}
		}
	}
	slices.Sort(normalized)
	return strings.Join(normalized, ",")
}

// ExcludeFields adds fields to the API projection exclusions, allocating query
// when needed. Existing query values are updated in place.
func ExcludeFields(query url.Values, fields ...string) url.Values {
	if len(fields) == 0 {
		return query
	}
	if query == nil {
		query = url.Values{}
	}
	if joined := JoinFields(slices.Concat(query["fields!"], fields)); joined != "" {
		query.Set("fields!", joined)
	}
	return query
}

// TripDataQuery omits heavyweight attachments from trip and itinerary responses.
func TripDataQuery(query url.Values) url.Values {
	return ExcludeFields(query, "documents", "emails")
}

// TripListQuery keeps the fields needed to filter travel status and display dates
// available, even when the caller selects or excludes specific fields.
func TripListQuery(query url.Values) url.Values {
	if query.Get("deleted") == "true" {
		query.Set("fields", "id")
		query.Del("fields!")
		return query
	}
	fields := []string{"owner", "guests", "has_dates", "starts_at", "ends_at"}
	if query.Get("fields") != "" {
		query.Set("fields", JoinFields(slices.Concat(query["fields"], fields)))
	}
	removeFieldsExclude(query, fields)
	return query
}

func removeFieldsExclude(query url.Values, fields []string) {
	if query.Get("fields!") == "" {
		return
	}
	blocked := map[string]bool{}
	for _, field := range fields {
		blocked[field] = true
	}
	kept := make([]string, 0, len(query["fields!"]))
	for _, value := range query["fields!"] {
		for part := range strings.SplitSeq(value, ",") {
			part = strings.TrimSpace(part)
			if part != "" && !blocked[part] {
				kept = append(kept, part)
			}
		}
	}
	if joined := JoinFields(kept); joined != "" {
		query.Set("fields!", joined)
	} else {
		query.Del("fields!")
	}
}

// AttachmentListQuery keeps invalid cursors from silently requesting a full
// download. The API subtracts two days before filtering by updated_at.
func AttachmentListQuery(since *string) (url.Values, bool) {
	if since == nil {
		return nil, true
	}
	raw := *since
	stamp, err := time.Parse(time.RFC3339, raw)
	if err != nil || stamp.AddDate(0, 0, -2).Year() < 1 {
		return nil, false
	}
	// time.Parse also accepts one-digit hours, commas, and out-of-range offsets.
	if raw[len("2006-01-02T15")] != ':' || strings.Contains(raw, ",") {
		return nil, false
	}
	if !strings.HasSuffix(raw, "Z") {
		offset := raw[len(raw)-5:]
		if offset[:2] > "23" || offset[3:] > "59" {
			return nil, false
		}
	}
	return url.Values{"updatedSince": {raw}}, true
}
