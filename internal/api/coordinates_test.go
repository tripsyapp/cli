package api

import (
	"encoding/json"
	"testing"
)

func TestCoordinates(t *testing.T) {
	for _, tc := range []struct {
		lat, lon any
		valid    bool
	}{{0, 0, true}, {json.Number("-90"), 180, true}, {91, 0, false}, {1, -181, false}, {nil, 1, false}} {
		err := ValidateActivityCoordinates(map[string]any{"latitude": tc.lat, "longitude": tc.lon})
		if (err == nil) != tc.valid {
			t.Errorf("%+v err=%v", tc, err)
		}
	}
}
