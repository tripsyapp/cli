package api

import "fmt"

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
