package mcpserver

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestAttachedEmailTools(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	listed, err := session.ListTools(testContext(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tripsy_emails_list", "tripsy_emails_show"} {
		tool := findTool(listed.Tools, name)
		if tool == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("missing read tool %s", name)
		}
	}
	for _, parent := range []string{"trip", "activity", "hosting", "transportation"} {
		t.Run(parent, func(t *testing.T) {
			base := "/v2/trip/12"
			input := map[string]any{"trip_id": "12", "parent_type": parent}
			if parent != "trip" {
				base += "/" + parent + "/34"
				input["parent_id"] = "34"
			}
			calls := 0
			setHandler(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Header.Get("Authorization") != "Token test-token" || r.Method != "GET" {
					t.Errorf("unexpected authentication or method")
				}
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == base+"/emails/56" {
					_, _ = w.Write([]byte(`{"id":56,"content":"<p>Original reservation</p>","attachments":[{"filename":"ticket.pdf","payload":"dGlja2V0"}]}`))
				} else if r.URL.Path == base+"/emails" {
					if r.URL.Query().Get("page") == "2" {
						_, _ = w.Write([]byte(`{"results":[{"id":57}],"next":null}`))
					} else {
						_, _ = w.Write([]byte(`{"results":[{"id":56,"content":"Original reservation"}],"next":"` + base + `/emails?page=2"}`))
					}
				} else {
					t.Errorf("unexpected path %s", r.URL)
					http.NotFound(w, r)
				}
			})
			res := callTool(t, session, "tripsy_emails_list", input)
			if res.IsError {
				t.Fatal(toolText(res))
			}
			data := structuredMap(t, res)["data"].(map[string]any)
			if len(data["results"].([]any)) != 2 || !strings.Contains(toolText(res), "Original reservation") {
				t.Fatal(data)
			}
			input["id"] = "56"
			res = callTool(t, session, "tripsy_emails_show", input)
			if res.IsError || !strings.Contains(toolText(res), "dGlja2V0") {
				t.Fatal(toolText(res))
			}
			if calls != 3 {
				t.Fatalf("calls=%d", calls)
			}
		})
	}
}

func TestAttachmentInputsAndPermissionErrors(t *testing.T) {
	calls := 0
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"detail":"Document access denied"}`))
	}))
	defer cleanup()
	for _, input := range []map[string]any{{"trip_id": ""}, {"trip_id": "1", "parent_type": "unknown"}, {"trip_id": "1", "parent_type": "activity"}, {"trip_id": "1", "parent_id": "2"}} {
		if res := callTool(t, session, "tripsy_emails_list", input); !res.IsError {
			t.Fatal("invalid parent accepted")
		}
	}
	if calls != 0 {
		t.Fatal("invalid inputs called API")
	}
	res := callTool(t, session, "tripsy_emails_show", map[string]any{"trip_id": "1", "id": "2"})
	if !res.IsError || !strings.Contains(toolText(res), "403") {
		t.Fatal(toolText(res))
	}
}

func TestBookingEmailSummaries(t *testing.T) {
	session, cleanup := connectTestSessionOptions(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/trip/12/activity/34/emails" || r.URL.Query().Has("summary_only") {
			t.Errorf("unexpected API request %s", r.URL)
		}
		if r.URL.Query().Get("page") == "2" {
			w.Write([]byte(`{"results":[{"id":57,"subject":"Hotel","attachments":[],"content":"private body"}]}`))
			return
		}
		w.Write([]byte(`{"unknown":"private","next":"/v2/trip/12/activity/34/emails?page=2","results":[{
            "id":9007199254740993,"subject":"Flight","date":"2026-05-07","body_preview":"Your flight",
            "content":"private HTML","unknown":"private",
            "attachments":[{"filename":"ticket.pdf","mail_content_type":"application/pdf","binary":"private bytes","payload":"private PDF"}],
            "activities":[{"id":34,"notes":"private"}],"hostings":[],"transportations":[{"id":"123"}]
        }]}`))
	}), Options{DisableRawRequest: true})
	defer cleanup()
	res := callTool(t, session, "tripsy_emails_list", map[string]any{"trip_id": "12", "parent_type": "activity", "parent_id": "34", "summary_only": true})
	if res.IsError || strings.Contains(toolText(res), "private") {
		t.Fatalf("unexpected response %s", toolText(res))
	}
	var want map[string]any
	decoder := json.NewDecoder(strings.NewReader(`{"count":2,"results":[
        {"id":"9007199254740993","subject":"Flight","date":"2026-05-07","body_preview":"Your flight",
        "attachments_count":1,"attachments":[{"filename":"ticket.pdf","mail_content_type":"application/pdf"}],
        "activities":["34"],"hostings":[],"transportations":["123"]},
        {"id":"57","subject":"Hotel","attachments_count":0,"attachments":[]}]}`))
	decoder.UseNumber()
	if err := decoder.Decode(&want); err != nil {
		t.Fatal(err)
	}
	if got := structuredMap(t, res)["data"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestBookingEmailSummaryErrors(t *testing.T) {
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/trip/1/emails":
			w.Write([]byte(`{"content":"private"}`))
		case "/v2/trip/2/emails":
			w.Write([]byte(`{"results":[{"id":{"payload":"private"}}]}`))
		case "/v2/trip/3/emails":
			http.Error(w, privateDetail, http.StatusForbidden)
		default:
			http.Error(w, privateDetail, http.StatusServiceUnavailable)
		}
	}))
	defer cleanup()
	for _, id := range []string{"1", "2"} {
		res := callTool(t, session, "tripsy_emails_list", map[string]any{"trip_id": id, "summary_only": true})
		if !res.IsError || toolText(res) != "Tripsy request failed" {
			t.Errorf("unexpected response %s", toolText(res))
		}
	}
	for _, summary := range []bool{false, true} {
		for id, status := range map[string]string{"3": "403", "4": "503"} {
			res := callTool(t, session, "tripsy_emails_list", map[string]any{"trip_id": id, "summary_only": summary})
			assertNoInternalDetails(t, res)
			if !res.IsError || toolText(res) != "Tripsy API returned HTTP "+status {
				t.Errorf("unexpected response %s", toolText(res))
			}
		}
	}
}

func TestBookingEmailSummaryInvalidPage(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	for name, body := range map[string]string{
		"trailing":             `{"results":[{"id":1}]} ` + privateDetail,
		"duplicate":            `{"results":[{"id":1,"id":2}]}`,
		"malformed attachment": `{"results":[{"id":1,"attachments":[{"payload":"` + privateDetail + `\x"}]}]}`,
		"invalid utf8":         `{"results":[{"id":1,"content":"` + "\xff" + `"}]}`,
		"invalid surrogate":    `{"results":[{"id":1,"subject":"\ud800"}]}`,
		"dropped":              `{"results":[{"id":1}]}`,
		"invalid id":           `{"results":[{"id":9223372036854775808}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			setHandler(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("page") != "2" {
					_, _ = w.Write([]byte(`{"results":[{"id":42,"subject":"` + privateDetail + `"}],"next":"/v2/trip/1/emails?page=2"}`))
					return
				}
				if name == "dropped" {
					w.Header().Set("Content-Length", "1024")
				}
				_, _ = w.Write([]byte(body))
			})
			res := callTool(t, session, "tripsy_emails_list", map[string]any{"trip_id": "1", "summary_only": true})
			assertNoInternalDetails(t, res)
			if !res.IsError || toolText(res) != "Tripsy request failed" {
				t.Fatalf("expected safe failure for %s", name)
			}
		})
	}
}
