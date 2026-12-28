package cli

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Trip listings can contain temporary download URLs and entire linked records.
// Only print the expected scalar fields, even for malformed rows.
func formatDocumentList(items []any, parent, parentID string) string {
	if items == nil {
		return "Unexpected document list. Use --json to inspect the response.\n"
	}
	if len(items) == 0 {
		return "No documents.\n"
	}
	var b strings.Builder
	const row = "%-8s  %-16s  %-18s  %s\n"
	fmt.Fprintf(&b, row, "ID", "Type", "Linked items", "Title")
	for _, item := range items {
		doc := objectMap(item)
		fmt.Fprintf(&b, row, documentListID(doc["id"]), documentListText(doc["file_type"]), documentLinks(doc, parent, parentID), documentListText(doc["title"]))
	}
	b.WriteString("Use show ID with the same trip and parent, or list --json for all fields.\n")
	return b.String()
}

func documentLinks(doc map[string]any, parent, parentID string) string {
	// Child lists omit relations. A trip list can include several linked items.
	if parent != "trip" {
		return parent + ":" + documentListID(parentID)
	}
	var links []string
	for _, rel := range []struct{ field, kind string }{
		{"activities", "activity"}, {"hostings", "hosting"}, {"transportations", "transportation"},
	} {
		children, _ := doc[rel.field].([]any)
		for _, child := range children {
			links = append(links, rel.kind+":"+documentListID(objectMap(child)["id"]))
		}
	}
	if len(links) == 0 {
		return "-"
	}
	return strings.Join(links, ", ")
}

func documentListID(value any) string {
	var id string
	switch v := value.(type) {
	case json.Number:
		id = v.String()
	case string:
		id = v
	}
	if n, err := strconv.ParseUint(id, 10, 63); err == nil && n > 0 {
		return id
	}
	return "-"
}

func documentListText(value any) string {
	text, _ := value.(string)
	if text == "" {
		return "-"
	}
	// Keep untrusted document names and file types on one terminal line.
	quoted := strconv.Quote(text)
	return quoted[1 : len(quoted)-1]
}
