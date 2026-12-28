package mcpserver

import "fmt"

// Check every row before filtering. Otherwise a missing roster can look like
// a followed trip, or a missing travel preference like a travelling guest.
func validateTripMemberships(data any, currentUserID string) error {
	root, _ := data.(map[string]any)
	rows, _ := root["results"].([]any)
	for _, row := range rows {
		trip, _ := row.(map[string]any)
		owner := membershipID(trip, "owner")
		guests, ok := trip["guests"].([]any)
		if owner == "" || !ok {
			return fmt.Errorf("missing trip membership")
		}
		// Preserve the existing owner fallback when no guest row matches.
		found := false
		for _, guest := range guests {
			member, _ := guest.(map[string]any)
			id := membershipID(member, "id")
			if id == "" {
				return fmt.Errorf("invalid guest identity")
			}
			if id == currentUserID {
				permissions, _ := member["permissions"].(map[string]any)
				if _, ok := permissions["is_travelling"].(bool); !ok || found {
					return fmt.Errorf("invalid travel preference")
				}
				found = true
			}
		}
		if !found && owner != currentUserID {
			return fmt.Errorf("missing current guest")
		}
	}
	return nil
}

// FilterTripList compares raw IDs. Reject whitespace that identityField would
// otherwise normalize into a match during validation.
func membershipID(row map[string]any, key string) string {
	id := identityField(row, key)
	if raw, ok := row[key].(string); ok && raw != id {
		return ""
	}
	return id
}

// Rebuild the filtered list from scalars so that neither MCP output includes
// guest details or extra fields from an API that ignores the projection.
func tripSummaries(data any) (map[string]any, error) {
	root, _ := data.(map[string]any)
	rows, ok := root["results"].([]any)
	if !ok {
		return nil, fmt.Errorf("expected trip results")
	}
	summaries := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		trip, _ := row.(map[string]any)
		dated, ok := trip["has_dates"].(bool)
		if !ok || identityField(trip, "id") == "" {
			return nil, fmt.Errorf("invalid trip summary")
		}
		entry := map[string]any{"id": trip["id"], "has_dates": dated}
		fields := []string{"name", "timezone"}
		if dated {
			fields = append(fields, "starts_at", "ends_at")
		}
		for _, key := range fields {
			// All four text fields can be null in the API.
			value, present := trip[key]
			if _, text := value.(string); !present || (value != nil && !text) {
				return nil, fmt.Errorf("invalid trip summary field")
			}
			entry[key] = value
		}
		summaries = append(summaries, entry)
	}
	return map[string]any{"count": len(summaries), "results": summaries}, nil
}
