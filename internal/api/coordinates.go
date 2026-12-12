package api

import (
	"encoding/json"
	"fmt"
	"math"
)

// ValidateActivityCoordinates checks a complete pair of map coordinates.
func ValidateActivityCoordinates(payload map[string]any) error {
	if n, ok := numericValue(payload["latitude"]); !ok || math.IsNaN(n) || math.Abs(n) > 90 {
		return fmt.Errorf("activity latitude is required and must be numeric within its geographic range. Activity creates must include both latitude and longitude so the Tripsy map is populated")
	}
	if n, ok := numericValue(payload["longitude"]); !ok || math.IsNaN(n) || math.Abs(n) > 180 {
		return fmt.Errorf("activity longitude is required and must be numeric within its geographic range. Activity creates must include both latitude and longitude so the Tripsy map is populated")
	}
	return nil
}

func numericValue(value any) (float64, bool) {
	switch v := value.(type) {
	case json.Number:
		n, err := v.Float64()
		return n, err == nil
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int8:
		return float64(v), true
	case int16:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint:
		return float64(v), true
	case uint8:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	default:
		return 0, false
	}
}
