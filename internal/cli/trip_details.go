package cli

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/output"
)

func formatTripList(title string, data any, fs *flagSet) string {
	items := results(data)
	if !fs.Bool("details") || len(items) == 0 {
		return formatObjects(title, data, "id", "name", "starts_at", "ends_at", "timezone")
	}

	// TripListQuery adds fields for travel status and dates. Honor the original
	// selection at display time while keeping the full row for date conversion.
	query := commonListQuery(fs)
	fields := strings.Split(api.JoinFields(query["fields"]), ",")
	excluded := strings.Split(api.JoinFields(query["fields!"]), ",")
	var b strings.Builder
	zones := displayZones{}
	for _, item := range items {
		row := objectMap(item)
		b.WriteString("Trip\n")
		for _, key := range orderedKeys(row, tripDetailFields) {
			if (query.Has("fields") && !slices.Contains(fields, key)) || slices.Contains(excluded, key) {
				continue
			}
			value, ok := zones.field(row, key)
			if !ok {
				continue
			}
			b.WriteString("  ")
			b.WriteString(tripDetailText(key))
			b.WriteString(":")
			if isDetailScalar(value) {
				b.WriteString(" ")
				b.WriteString(tripDetailText(formatDetailScalar(value)))
			} else {
				b.WriteByte('\n')
				for line := range strings.SplitSeq(output.Pretty(value), "\n") {
					b.WriteString("    ")
					b.WriteString(tripDetailText(line))
					b.WriteByte('\n')
				}
				continue
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func tripDetailText(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
	}) {
		return s
	}
	quoted := strconv.Quote(s)
	return quoted[1 : len(quoted)-1]
}
