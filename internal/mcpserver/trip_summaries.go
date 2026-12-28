package mcpserver

import "fmt"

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
