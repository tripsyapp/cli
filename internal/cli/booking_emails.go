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

// The metadata decoder skips large payloads, but may retain other fields for
// pagination and MCP. Build the script result from known scalars only.
func bookingEmailSummaries(items []any) (map[string]any, error) {
	if items == nil {
		return nil, fmt.Errorf("expected booking email results")
	}
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		email := objectMap(item)
		id, err := strconv.ParseUint(valueString(email, "id"), 10, 63)
		files, ok := email["attachments"].([]any)
		if err != nil || id == 0 || !ok || !nullableText(email["subject"]) || !nullableText(email["date"]) {
			return nil, fmt.Errorf("invalid booking email metadata")
		}
		attachments := make([]map[string]any, 0, len(files))
		for _, file := range files {
			info := objectMap(file)
			if info == nil || !nullableText(info["filename"]) || !nullableText(info["mail_content_type"]) {
				return nil, fmt.Errorf("invalid booking attachment metadata")
			}
			attachments = append(attachments, map[string]any{
				"filename": info["filename"], "mail_content_type": info["mail_content_type"],
			})
		}
		row := map[string]any{
			"id": email["id"], "date": email["date"], "subject": email["subject"], "attachments": attachments,
		}
		if preview, ok := email["body_preview"].(string); ok {
			row["body_preview"] = preview
		}
		rows = append(rows, row)
	}
	return map[string]any{"count": len(rows), "results": rows}, nil
}

func nullableText(value any) bool {
	_, ok := value.(string)
	return value == nil || ok
}
