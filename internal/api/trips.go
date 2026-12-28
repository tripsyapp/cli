package api

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

func TripIndexQuery() url.Values {
	return url.Values{"fields": {"id,name"}}
}

// TripIndex rebuilds the list from scalar fields only. A server can ignore
// the projection or omit it in a pagination link.
func TripIndex(data any) (map[string]any, error) {
	root, _ := data.(map[string]any)
	rows, ok := root["results"].([]any)
	if !ok {
		return nil, fmt.Errorf("expected trip results")
	}
	// A completed listing must not have a continuation. Also reject a
	// short listing if the API advertised more rows than we received.
	if root["next"] != nil && root["next"] != "" {
		return nil, fmt.Errorf("invalid trip index pagination")
	}
	if count, ok := root["count"].(json.Number); ok {
		n, err := count.Int64()
		if err != nil || n != int64(len(rows)) {
			return nil, fmt.Errorf("incomplete trip index")
		}
	}
	entries := make([]any, 0, len(rows))
	for _, row := range rows {
		trip, _ := row.(map[string]any)
		var validID bool
		switch id := trip["id"].(type) {
		case json.Number:
			_, err := id.Int64()
			validID = err == nil
		case string:
			validID = strings.TrimSpace(id) != ""
		}
		// Names are nullable. Preserve unnamed trips and duplicate names.
		name := trip["name"]
		_, isText := name.(string)
		if !validID || (name != nil && !isText) {
			return nil, fmt.Errorf("invalid trip index entry")
		}
		entries = append(entries, map[string]any{"id": trip["id"], "name": name})
	}
	return map[string]any{"count": len(entries), "results": entries}, nil
}

// FilterTripList selects active trips by the current user’s participation.
func FilterTripList(data any, currentUserID string, travelling bool) {
	root, ok := data.(map[string]any)
	if !ok {
		return
	}
	items, ok := root["results"].([]any)
	if !ok {
		return
	}
	filtered := make([]any, 0, len(items))
	for _, item := range items {
		if tripUserTravelling(item, currentUserID) == travelling {
			filtered = append(filtered, item)
		}
	}
	root["results"] = filtered
	root["count"] = len(filtered)
}

func tripUserTravelling(item any, currentUserID string) bool {
	trip, ok := item.(map[string]any)
	if !ok {
		return false
	}
	for _, guest := range anySlice(trip["guests"]) {
		guestMap, ok := guest.(map[string]any)
		if !ok || fmt.Sprint(guestMap["id"]) != currentUserID {
			continue
		}
		permissions, _ := guestMap["permissions"].(map[string]any)
		if value, ok := permissions["is_travelling"].(bool); ok {
			return value
		}
		return true
	}
	return fmt.Sprint(trip["owner"]) == currentUserID
}

func anySlice(value any) []any {
	items, _ := value.([]any)
	return items
}
