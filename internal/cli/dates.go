package cli

import (
	"time"
	_ "time/tzdata"
)

// Cache zone lookups for the lifetime of one output table.
type displayZones map[string]*time.Location

func (zones displayZones) field(object map[string]any, key string) (any, bool) {
	value, ok := object[key]
	if !ok {
		return nil, false
	}
	var zoneField string
	switch key {
	case "starts_at", "ends_at":
		if object["has_dates"] == false {
			return nil, false
		}
		zoneField = "timezone"
	case "departure_at":
		zoneField = "departure_timezone"
	case "arrival_at":
		zoneField = "arrival_timezone"
	default:
		return value, true
	}
	zone, _ := object[zoneField].(string)
	raw, _ := value.(string)
	if zone == "" || zone == "Local" || raw == "" {
		return value, true
	}
	stamp, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return value, true
	}
	loc, seen := zones[zone]
	if !seen {
		loc, _ = time.LoadLocation(zone)
		zones[zone] = loc
	}
	if loc == nil {
		return value, true
	}
	return stamp.In(loc).Format(time.RFC3339Nano), true
}
