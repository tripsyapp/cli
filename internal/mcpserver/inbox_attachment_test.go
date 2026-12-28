package mcpserver

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestInboxOnlyAttachmentType(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	listed, err := session.ListTools(testContext(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if strings.Contains(toolSchemaString(t, tool), "only_attachment_type") != (tool.Name == "tripsy_inbox_show") {
			t.Errorf("unexpected only_attachment_type schema for %s", tool.Name)
		}
	}
	calls := 0
	setHandler(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || r.URL.RequestURI() != "/v1/automation/emails/56" || r.Header.Get("Authorization") != "Token test-token" {
			t.Error("unexpected upstream request")
		}
		w.Write([]byte(`{"id":56,"content":"private body","attachments":[
    {"filename":"../Trip.ics ","mail_content_type":"application/pdf","payload":"private sibling"},
    {"filename":"../Trip.ics ","mail_content_type":"text/calendar","payload":"BEGIN:VCALENDAR\r\n","content_transfer_encoding":"7bit","id":9007199254740993,"unknown":{"payload":"private"}},
    {"filename":null,"mail_content_type":"text/plain","payload":"ticket"}
  ]}`))
	})
	args := map[string]any{"id": "56"}
	for _, want := range []map[string]any{
		{"id": "9007199254740993", "filename": "../Trip.ics ", "mail_content_type": "text/calendar", "content_transfer_encoding": "7bit", "payload": "BEGIN:VCALENDAR\r\n"},
		{"mail_content_type": "text/plain", "payload": "ticket"},
	} {
		args["only_attachment_type"] = want["mail_content_type"]
		res := callTool(t, session, "tripsy_inbox_show", args)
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
	delete(args, "only_attachment_type")
	original := callTool(t, session, "tripsy_inbox_show", args)
	if !strings.Contains(toolText(original), "private body") || !strings.Contains(toolText(original), "private sibling") || calls != 3 {
		t.Error("default changed or extra GETs")
	}
}

func TestInboxOnlyAttachmentTypeErrors(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	setHandler(func(_ http.ResponseWriter, _ *http.Request) { t.Error("invalid selector reached the API") })
	args := map[string]any{"id": "56"}
	for _, input := range []any{nil, false, []any{}, map[string]any{}, "", " ", "text", "text/*", " text/calendar", "text/calendar\n", "text/calendar,application/pdf"} {
		args["only_attachment_type"] = input
		res, err := session.CallTool(testContext(t), &mcp.CallToolParams{Name: "tripsy_inbox_show", Arguments: args})
		if err == nil && !res.IsError {
			t.Errorf("accepted invalid selector %#v", input)
		}
	}
	args["only_attachment_type"] = "text/calendar"
	args["omit_attachment_payloads"] = true
	if res := callTool(t, session, "tripsy_inbox_show", args); !res.IsError || !strings.Contains(toolText(res), "choose either") {
		t.Fatal("conflicting options accepted")
	}
	delete(args, "omit_attachment_payloads")
	const file = `{"filename":"a","mail_content_type":"text/calendar","payload":"private"}`
	for _, attachments := range []string{
		`null`, `{}`, `[]`,
		`[{"mail_content_type":"Text/Calendar","payload":"private"}]`,
		`[{"mail_content_type":"text/calendar; charset=utf-8","payload":"private"}]`,
		`[` + file + `,{"filename":"b","mail_content_type":"text/calendar","payload":"private"}]`,
		`[` + file + `,null]`,
		`[` + file + `,{"mail_content_type":"not-a-type"}]`,
		`[` + file + `,{"mail_content_type":{}}]`,
		`[{"mail_content_type":"text/calendar","payload":null}]`,
		`[{"mail_content_type":"text/calendar","payload":{"private":true}}]`,
		`[{"filename":["private"],"mail_content_type":"text/calendar","payload":"private"}]`,
	} {
		setHandler(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(`{"id":56,"content":"private","attachments":` + attachments + `}`))
		})
		res := callTool(t, session, "tripsy_inbox_show", args)
		if !res.IsError || res.StructuredContent != nil || strings.Contains(toolText(res), "private") {
			t.Errorf("selection failed open for %s", attachments)
		}
	}
	setHandler(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, privateDetail, http.StatusForbidden) })
	res := callTool(t, session, "tripsy_inbox_show", args)
	assertNoInternalDetails(t, res)
	if !res.IsError || toolText(res) != "Tripsy API returned HTTP 403" {
		t.Error("permission error lost")
	}
}

// Both requests fetch the same original email and deliver a calendar invite
// over a 25 Mbit/s client link. The sibling PDF is only needed in full mode.
func BenchmarkInboxCalendarAttachment(b *testing.B) {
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
	benchmarkEmailResponse(b, email, "tripsy_inbox_show", "BEGIN:VCALENDAR", 3_125_000, map[string]string{
		"full":     `{"id":"100"}`,
		"calendar": `{"id":"100","only_attachment_type":"text/calendar"}`,
	})
}
