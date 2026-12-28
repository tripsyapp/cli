package mcpserver

import (
	"io"
	"net/http"
	"testing"
)

func TestEmailShowVerifiesIdentity(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	const fields = `"subject":"` + privateDetail + `","attachments":[{"filename":"ticket.pdf","mail_content_type":"application/pdf","payload":"` + privateDetail + `"}]}`
	for _, mode := range []struct {
		name, tool string
		args       map[string]any
	}{
		{"inbox", "tripsy_inbox_show", map[string]any{}},
		{"booking", "tripsy_emails_show", map[string]any{"trip_id": "12"}},
		{"inbox body", "tripsy_inbox_show", map[string]any{"omit_attachment_payloads": true}},
		{"inbox attachment", "tripsy_inbox_show", map[string]any{"only_attachment_type": "application/pdf"}},
		{"booking body", "tripsy_emails_show", map[string]any{"trip_id": "12", "omit_attachment_payloads": true}},
		{"one attachment", "tripsy_emails_show", map[string]any{"trip_id": "12", "attachment_only": map[string]string{"filename": "ticket.pdf", "mail_content_type": "application/pdf"}}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, requested, body string
				valid                 bool
			}{
				{"mismatch", "42", `{"id":43,` + fields, false},
				{"large mismatch", "9007199254740993", `{"id":9007199254740992,` + fields, false},
				{"opaque mismatch", "0abc", `{"id":"abc",` + fields, false},
				{"missing", "42", `{` + fields, false},
				{"invalid", "42", `{"id":false,` + fields, false},
				{"API error", "42", `{"detail":"` + privateDetail + `"}`, false},
				{"error with matching ID", "42", `{"id":42,"error":"failed",` + fields, false},
				{"message only", "42", `{"id":42,"message":"` + privateDetail + `"}`, false},
				{"error detail", "42", `{"id":42,"detail":"failed",` + fields, false},
				{"errors", "42", `{"id":42,"errors":[{}],` + fields, false},
				{"failed", "42", `{"id":42,"success":false,` + fields, false},
				{"plain text", "42", privateDetail, false},
				{"truncated", "42", `{"id":42,"subject":"` + privateDetail + `"`, false},
				{"padded", " 00042 ", `{"id":42,` + fields, true},
				{"quoted", "42", `{"id":"42",` + fields, true},
				{"opaque", "a/b", `{"id":"a/b",` + fields, true},
				{"large", "9007199254740993", `{"id":9007199254740993,` + fields, true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					setHandler(func(w http.ResponseWriter, _ *http.Request) {
						if tc.name != "plain text" {
							w.Header().Set("Content-Type", "application/json")
						}
						_, _ = io.WriteString(w, tc.body)
					})
					mode.args["id"] = tc.requested
					res := callTool(t, session, mode.tool, mode.args)
					if tc.valid {
						if res.IsError || res.StructuredContent == nil {
							t.Error("matching email rejected")
						}
						return
					}
					assertNoInternalDetails(t, res)
					if text := toolText(res); text != "could not verify the requested email" && text != "Tripsy request failed" {
						t.Error("unexpected client error")
					}
					if !res.IsError || res.StructuredContent != nil {
						t.Error("unverified email accepted")
					}
				})
			}
		})
	}
}
