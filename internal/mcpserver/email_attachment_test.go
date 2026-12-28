package mcpserver

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/config"
)

func TestEmailAttachmentOnly(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	listed, err := session.ListTools(testContext(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if strings.Contains(toolSchemaString(t, tool), "attachment_only") != (tool.Name == "tripsy_emails_show") {
			t.Errorf("unexpected attachment_only schema for %s", tool.Name)
		}
	}
	calls := 0
	setHandler(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || r.URL.RequestURI() != "/v2/trip/12/activity/34/emails/56" || r.Header.Get("Authorization") != "Token test-token" {
			t.Error("unexpected upstream request")
		}
		w.Write([]byte(`{"id":56,"content":"private body","attachments":[
            {"filename":"Ticket.pdf","mail_content_type":"application/pdf","payload":"private sibling"},
            {"filename":"ticket.pdf","mail_content_type":"application/pdf","payload":"dGlja2V0","binary":true,"content_transfer_encoding":"base64","id":9007199254740993,"extra":"private"},
            {"filename":"../Trip.ics ","mail_content_type":"text/calendar","payload":"BEGIN:VCALENDAR\r\n","binary":false,"charset":"utf-8","content_disposition":"attachment","content_id":"cid","unknown":{"payload":"private"}}
        ]}`))
	})
	args := map[string]any{"trip_id": "12", "parent_type": "activity", "parent_id": "34", "id": "56"}
	for _, want := range []map[string]any{
		{"id": "9007199254740993", "filename": "ticket.pdf", "mail_content_type": "application/pdf", "binary": true, "content_transfer_encoding": "base64", "payload": "dGlja2V0"},
		{"filename": "../Trip.ics ", "mail_content_type": "text/calendar", "binary": false, "charset": "utf-8", "content_disposition": "attachment", "content_id": "cid", "payload": "BEGIN:VCALENDAR\r\n"},
	} {
		args["attachment_only"] = map[string]any{"filename": want["filename"], "mail_content_type": want["mail_content_type"]}
		res := callTool(t, session, "tripsy_emails_show", args)
		wire, err := json.Marshal(res)
		if err != nil || res.IsError || strings.Contains(string(wire), "private") {
			t.Fatal("error or unrelated content in response")
		}
		expected := map[string]any{"id": "56", "attachments": []any{want}}
		var fallback map[string]any
		if err := json.Unmarshal([]byte(toolText(res)), &fallback); err != nil {
			t.Fatal(err)
		}
		for _, envelope := range []map[string]any{fallback, structuredMap(t, res)} {
			if !reflect.DeepEqual(envelope["data"], expected) {
				t.Error("attachment data changed")
			}
		}
	}
	delete(args, "attachment_only")
	original := callTool(t, session, "tripsy_emails_show", args)
	if !strings.Contains(toolText(original), "private sibling") || !strings.Contains(toolText(original), "private body") || calls != 3 {
		t.Fatal("default changed or extra GETs")
	}
}

func TestEmailAttachmentOnlyErrors(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	args := map[string]any{"id": "56", "trip_id": "12"}
	for _, input := range []any{
		nil, false,
		[]any{},
		map[string]string{},
		map[string]string{"filename": "", "mail_content_type": ""},
		map[string]string{"filename": " ", "mail_content_type": "application/pdf"},
		map[string]string{"filename": "x", "mail_content_type": ""},
		map[string]any{"filename": false, "mail_content_type": "application/pdf"},
		map[string]any{"filename": "x", "mail_content_type": nil},
	} {
		args["attachment_only"] = input
		res, err := session.CallTool(testContext(t), &mcp.CallToolParams{Name: "tripsy_emails_show", Arguments: args})
		if err == nil && !res.IsError {
			t.Errorf("accepted invalid selector %#v", input)
		}
	}
	args["attachment_only"] = map[string]string{"filename": "x", "mail_content_type": "application/pdf"}
	const file = `{"filename":"x","mail_content_type":"application/pdf","payload":"private"}`
	for _, body := range []string{
		`{"id":57,"attachments":[` + file + `]}`,
		`{"id":56,"attachments":[]}`,
		`{"id":56,"attachments":[` + file + `,` + file + `]}`,
		`{"id":56,"attachments":[` + file + `,{"filename":"x","mail_content_type":"text/plain"}]}`,
		`{"id":56,"attachments":[{"filename":"x","mail_content_type":"text/plain","payload":"private"}]}`,
		`{"id":56,"attachments":[{"filename":"x","mail_content_type":"application/pdf","payload":null}]}`,
		`{"id":56,"attachments":[{"filename":"x","mail_content_type":"application/pdf","payload":{"private":true}}]}`,
		`{"id":56,"attachments":[{"filename":["private"]}]}`,
	} {
		setHandler(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) })
		res := callTool(t, session, "tripsy_emails_show", args)
		if !res.IsError || res.StructuredContent != nil || strings.Contains(toolText(res), "private") {
			t.Error("selection failed open")
		}
	}
	setHandler(func(w http.ResponseWriter, r *http.Request) { http.Error(w, privateDetail, http.StatusForbidden) })
	res := callTool(t, session, "tripsy_emails_show", args)
	assertNoInternalDetails(t, res)
	if !res.IsError || toolText(res) != "Tripsy API returned HTTP 403" {
		t.Error("permission error lost")
	}
}

// Compare the same calendar invite with or without a sibling 1 MiB PDF on
// the MCP wire. The API response is unchanged and no link delay is simulated.
func BenchmarkBookingEmailAttachment(b *testing.B) {
	email, err := json.Marshal(map[string]any{
		"id": 100, "content": strings.Repeat("<p>Booking confirmed</p>", 800),
		"attachments": []any{
			map[string]any{"filename": "booking.pdf", "mail_content_type": "application/pdf", "payload": base64.StdEncoding.EncodeToString(make([]byte, 1<<20))},
			map[string]any{"filename": "calendar.ics", "mail_content_type": "text/calendar", "payload": "BEGIN:VCALENDAR\r\n" + strings.Repeat("A", 2000)},
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(email)
	}))
	defer backend.Close()
	server := NewWithClientOptions(api.NewClient(backend.URL, "test-token"), config.NewStore(b.TempDir()), Options{DisableRawRequest: true})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
	for mode, args := range map[string]string{
		"full":     `{"trip_id":"42","id":"100"}`,
		"selected": `{"trip_id":"42","id":"100","attachment_only":{"filename":"calendar.ics","mail_content_type":"text/calendar"}}`,
	} {
		b.Run(mode, func(b *testing.B) {
			body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tripsy_emails_show","arguments":` + args + `}}`
			var size int
			for b.Loop() {
				req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json, text/event-stream")
				res := httptest.NewRecorder()
				handler.ServeHTTP(res, req)
				if res.Code != 200 || !bytes.Contains(res.Body.Bytes(), []byte("BEGIN:VCALENDAR")) || bytes.Contains(res.Body.Bytes(), []byte("booking.pdf")) != (mode == "full") {
					b.Fatal("incorrect files")
				}
				size = res.Body.Len()
			}
			b.ReportMetric(float64(size), "response-B/op")
		})
	}
}

func TestAttachmentOnlyIncompatibleOptions(t *testing.T) {
	session, _ := connectTableSession(t, Options{DisableRawRequest: true})
	args := map[string]any{"trip_id": "12", "id": "56", "attachment_only": map[string]string{"filename": "x", "mail_content_type": "application/pdf"}, "omit_attachment_payloads": true}
	res := callTool(t, session, "tripsy_emails_show", args)
	if !res.IsError || !strings.Contains(toolText(res), "choose either") {
		t.Fatal("conflicting options accepted")
	}
}
