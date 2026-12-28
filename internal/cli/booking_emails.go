package cli

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Only print expected scalar fields. A malformed email must never fall back to
// printing the entire record, which may contain large attachment payloads.
func formatBookingEmails(items []any) string {
	if items == nil {
		return "Unexpected booking email list. Use --json to inspect the response.\n"
	}
	if len(items) == 0 {
		return "No booking emails.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%-8s  %-20s  %5s  %s\n", "ID", "Date", "Files", "Subject")
	for _, item := range items {
		email := objectMap(item)
		count := "-"
		if files, ok := email["attachments"].([]any); ok {
			count = strconv.Itoa(len(files))
		}
		fmt.Fprintf(&b, "%-8s  %-20s  %5s  %s\n", bookingEmailField(email["id"]), bookingEmailField(email["date"]), count, bookingEmailField(email["subject"]))
	}
	b.WriteString("Use show ID with the same trip and parent for one email, or list --json for all details.\n")
	return b.String()
}

func bookingEmailField(value any) string {
	switch v := value.(type) {
	case string:
		if v != "" {
			// Render control characters literally so untrusted mail stays on one line.
			quoted := strconv.Quote(v)
			return quoted[1 : len(quoted)-1]
		}
	case json.Number:
		return v.String()
	}
	return "-"
}
