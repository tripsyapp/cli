package cli

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tripsyapp/cli/v2/internal/output"
)

// Copy only the containers on the way to a nonempty attachment payload.
// Keep the original response intact for JSON consumers.
func terminalBookingEmail(data any) any {
	email := objectMap(data)
	files, _ := email["attachments"].([]any)
	var displayed []any
	for i, item := range files {
		file := objectMap(item)
		if payload := file["payload"]; payload == nil || payload == "" {
			continue
		}
		if displayed == nil {
			displayed = slices.Clone(files)
		}
		copyFile := maps.Clone(file)
		copyFile["payload"] = "[attachment omitted. Use --json for the original]"
		displayed[i] = copyFile
	}
	if displayed == nil {
		return data
	}
	result := maps.Clone(email)
	result["attachments"] = displayed
	return result
}

func writeBookingEmail(w io.Writer, data any) error {
	var b strings.Builder
	if err := output.Render(&b, output.Options{IsTerminal: true}, output.Result{Data: terminalBookingEmail(data)}); err != nil {
		return err
	}
	// JSON already escapes C0 controls. Escape DEL, C1 and bidi controls in
	// untrusted message fields while preserving their decoded JSON values.
	text := b.String()
	var escaped strings.Builder
	start := 0
	for i, r := range text {
		if (r >= 0x7f && r <= 0x9f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			if start == 0 {
				escaped.Grow(len(text))
			}
			escaped.WriteString(text[start:i])
			fmt.Fprintf(&escaped, "\\u%04x", r)
			start = i + utf8.RuneLen(r)
		}
	}
	if start != 0 {
		escaped.WriteString(text[start:])
		text = escaped.String()
	}
	_, err := io.WriteString(w, text)
	return err
}
