package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/config"
)

func TestDocumentReadAndMutationRouting(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	for _, parent := range []string{"trip", "activity", "hosting", "transportation"} {
		t.Run(parent, func(t *testing.T) {
			parentFields := map[string]any{"trip_id": "12", "parent_type": parent}
			suffix := ""
			if parent != "trip" {
				parentFields["parent_id"] = "34"
				suffix = "/" + parent + "/34"
			}
			calls := 0
			setHandler(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("Content-Type", "application/json")
				if r.Header.Get("Authorization") != "Token test-token" {
					t.Error("missing request auth")
				}
				if r.Method == "GET" {
					switch r.URL.Path {
					case "/v2/trip/12" + suffix + "/documents":
						if r.URL.Query().Get("page") == "2" {
							_, _ = w.Write([]byte(`{"results":[{"id":57}],"next":null}`))
						} else {
							_, _ = w.Write([]byte(`{"results":[{"id":56,"activity":{"id":34}}],"next":"/v2/trip/12` + suffix + `/documents?page=2"}`))
						}
					case "/v2/trip/12" + suffix + "/documents/56":
						_, _ = w.Write([]byte(`{"id":56,"description":"Original","file_type":"application/pdf"}`))
					case "/v1/documents/56/get":
						_, _ = w.Write([]byte(`{"download_url":"https://tripsy.s3.amazonaws.com/signed","expires_at":"2026-10-01T20:00:00Z"}`))
					default:
						t.Errorf("unexpected path %s", r.URL)
					}
				} else if r.Method == "POST" {
					if r.URL.Path != "/v1/trip/12"+suffix+"/documents" {
						t.Errorf("attach path %s", r.URL)
					}
					var payload map[string]any
					_ = json.NewDecoder(r.Body).Decode(&payload)
					if payload["url"] != "https://example.com/ticket" || payload["file_type"] != "url" {
						t.Errorf("invalid attachment payload %v", payload)
					}
					_, _ = w.Write([]byte(`{"id":56}`))
				} else if r.Method == "DELETE" {
					if r.URL.Path != "/v1/trip/12"+suffix+"/documents/56" {
						t.Errorf("delete path %s", r.URL)
					}
				} else {
					t.Errorf("unexpected method %s", r.Method)
				}
			})
			list := callTool(t, session, "tripsy_documents_list", parentFields)
			if list.IsError {
				t.Fatal(toolText(list))
			}
			if len(structuredMap(t, list)["data"].(map[string]any)["results"].([]any)) != 2 {
				t.Fatal(toolText(list))
			}
			parentFields["id"] = "56"
			res := callTool(t, session, "tripsy_documents_show", parentFields)
			if res.IsError || !strings.Contains(toolText(res), "Original") {
				t.Fatal(toolText(res))
			}
			res = callTool(t, session, "tripsy_documents_get", map[string]any{"id": "56"})
			if res.IsError || !strings.Contains(toolText(res), "expires_at") {
				t.Fatal(toolText(res))
			}
			delete(parentFields, "id")
			parentFields["url"] = "https://example.com/ticket"
			res = callTool(t, session, "tripsy_documents_attach", parentFields)
			if res.IsError {
				t.Fatal(toolText(res))
			}
			delete(parentFields, "url")
			parentFields["id"] = "56"
			res = callTool(t, session, "tripsy_documents_delete", parentFields)
			if res.IsError {
				t.Fatal(toolText(res))
			}
			if calls != 6 {
				t.Fatalf("calls=%d", calls)
			}
		})
	}
}

func TestDocumentUpdatePreservesFieldsAndMovesExclusively(t *testing.T) {
	calls := 0
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "PATCH" || r.URL.Path != "/v1/documents/56" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if len(payload) != 3 || payload["title"] != "" || payload["description"] != "Updated" || payload["hosting_id"] != "34" {
			t.Errorf("wrong payload %v", payload)
		}
	}))
	defer cleanup()
	res := callTool(t, session, "tripsy_documents_update", map[string]any{"id": "56", "title": "", "description": "Updated", "hosting_id": "34"})
	if res.IsError {
		t.Fatal(toolText(res))
	}
	for _, input := range []map[string]any{{"id": "56"}, {"id": "56", "trip_id": "12", "activity_id": "34"}, {"id": "56", "trip_id": " "}} {
		if res := callTool(t, session, "tripsy_documents_update", input); !res.IsError {
			t.Fatal("invalid update accepted")
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestDocumentUploadPrepareAndFileFinalization(t *testing.T) {
	calls := 0
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if r.URL.Path == "/v1/storage/uploads" {
			if payload["purpose"] != "document" || payload["visibility"] != "private" || payload["parent_type"] != "activity" || payload["parent_id"] != "34" || payload["content_length"] != float64(1024) {
				t.Errorf("wrong upload payload %v", payload)
			}
			_, _ = w.Write([]byte(`{"object_key":"documents/private/a.pdf","upload_token":"signed-receipt","visibility":"private"}`))
		} else if r.URL.Path == "/v1/trip/12/activity/34/documents" {
			if payload["url"] != "documents/private/a.pdf" || payload["upload_token"] != "signed-receipt" || payload["file_type"] != "application/pdf" {
				t.Errorf("wrong finalize payload %v", payload)
			}
			_, _ = w.Write([]byte(`{"id":56}`))
		} else {
			t.Errorf("unexpected path %s", r.URL)
		}
	}))
	defer cleanup()
	parent := map[string]any{"trip_id": "12", "parent_type": "activity", "parent_id": "34", "filename": "ticket.pdf", "content_type": "application/pdf"}
	// JSON Schema accepts integral decimals and exponents. Decoding into int64 rejected both.
	var receipt map[string]any
	for _, length := range []json.Number{"1024", "1024.0", "1.024e3"} {
		parent["content_length"] = length
		res := callTool(t, session, "tripsy_documents_upload_prepare", parent)
		if res.IsError {
			t.Fatalf("content_length %s: %s", length, toolText(res))
		}
		receipt = structuredMap(t, res)["data"].(map[string]any)
		if receipt["object_key"] != "documents/private/a.pdf" || receipt["upload_token"] != "signed-receipt" {
			t.Fatalf("content_length %s: missing or incorrect upload receipt", length)
		}
	}
	res := callTool(t, session, "tripsy_documents_attach", map[string]any{"trip_id": "12", "parent_type": "activity", "parent_id": "34", "url": receipt["object_key"], "file_type": "application/pdf", "upload_token": receipt["upload_token"]})
	if res.IsError {
		t.Fatal(toolText(res))
	}
	if calls != 4 {
		t.Fatal(calls)
	}
}

func TestDocumentAttachConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		confirmed bool
	}{
		{"created", 201, `{"id":56,"description":null,"title":"ticket.pdf"}`, true},
		{"quoted", 200, `{"id":"56"}`, true},
		{"padded", 201, `{"id":"00056","success":true,"error":null,"errors":null,"detail":null}`, true},
		{"empty", 204, "", false},
		{"null", 200, "null", false},
		{"null id", 201, `{"id":null}`, false},
		{"invalid id", 200, `{"id":false}`, false},
		{"zero", 201, `{"id":0}`, false},
		{"negative", 201, `{"id":-56}`, false},
		{"fractional", 201, `{"id":56.1}`, false},
		{"nondecimal", 201, `{"id":"abc"}`, false},
		{"overflow", 201, `{"id":"18446744073709551616"}`, false},
		{"error", 200, `{"id":56,"error":"` + privateDetail + `"}`, false},
		{"errors", 200, `{"id":56,"errors":["` + privateDetail + `"]}`, false},
		{"failed", 200, `{"id":56,"success":false,"message":"` + privateDetail + `"}`, false},
		{"missing id", 200, `{"detail":"` + privateDetail + `"}`, false},
		{"error with id", 200, `{"id":56,"detail":"` + privateDetail + `"}`, false},
		{"plain text", 200, privateDetail, false},
		{"truncated", 200, `{"id":56,"title":"` + privateDetail + `"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			client := api.NewClient("https://api.test", "test-token")
			client.HTTPClient = &http.Client{Transport: documentRoundTripper(func(r *http.Request) (*http.Response, error) {
				calls = append(calls, r.Method+" "+r.URL.Path)
				status, body := tc.status, tc.body
				switch r.URL.Path {
				case "/v1/storage/uploads":
					status, body = 200, `{"upload_url":"https://private-docs.s3.amazonaws.com/documents/private/a.pdf?X-Amz-Signature=test","bucket":"private-docs","visibility":"private","method":"PUT","object_key":"documents/private/a.pdf","upload_token":"receipt","headers":{"Content-Type":"application/pdf","Content-Length":"6"}}`
				case "/documents/private/a.pdf":
					status, body = 200, ""
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			session, cleanup := connectInMemory(t, NewWithClientOptions(client, config.NewStore(t.TempDir()), Options{DisableRawRequest: true}))
			defer cleanup()

			direct := callTool(t, session, "tripsy_documents_attach", map[string]any{"trip_id": "12", "url": "https://example.com/ticket"})
			inline := callTool(t, session, "tripsy_documents_upload", map[string]any{"trip_id": "12", "filename": "ticket.pdf", "content_type": "application/pdf", "content_base64": "dGlja2V0"})
			want := []string{"POST /v1/trip/12/documents", "POST /v1/storage/uploads", "PUT /documents/private/a.pdf", "POST /v1/trip/12/documents"}
			if !reflect.DeepEqual(calls, want) {
				t.Errorf("unexpected requests %v", calls)
			}
			for _, res := range []*mcp.CallToolResult{direct, inline} {
				assertNoInternalDetails(t, res)
				if res.IsError == tc.confirmed {
					t.Error("incorrect attachment confirmation")
				}
				if tc.confirmed && (structuredMap(t, res)["summary"] != "Document attached" || !strings.Contains(toolText(res), "56")) {
					t.Error("missing confirmed document")
				}
			}
			if tc.confirmed {
				return
			}
			if direct.StructuredContent != nil || !inline.IsError {
				t.Fatal("unverified document returned as a success")
			}
			if text := toolText(direct); text != "Tripsy request failed" && !strings.Contains(text, "Check the destination") {
				t.Error("unexpected attachment error")
			}
			data := structuredMap(t, inline)["data"].(map[string]any)
			args := data["retry_arguments"].(map[string]any)
			if data["uploaded"] != true || args["upload_token"] != "receipt" || args["url"] != "documents/private/a.pdf" || !strings.Contains(toolText(inline), "only if you confirm it is missing") {
				t.Error("lost attachment recovery details")
			}
		})
	}
}

func TestDocumentInvalidUploadsNeverReachAPI(t *testing.T) {
	calls := 0
	session, cleanup := connectTestSession(t, "test-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(403) }))
	defer cleanup()
	for _, input := range []map[string]any{
		{"trip_id": "1", "filename": "/etc/passwd", "content_type": "text/plain", "content_length": 10},
		{"trip_id": "1", "filename": "a.pdf", "content_type": "application/pdf", "content_length": 26214401},
		{"trip_id": "1", "filename": "a.pdf", "content_type": "application/pdf", "content_length": 0},
	} {
		if res := callTool(t, session, "tripsy_documents_upload_prepare", input); !res.IsError {
			t.Fatal("invalid upload accepted")
		}
	}
	for _, input := range []map[string]any{
		{"trip_id": "1", "url": "file:///etc/passwd"},
		{"trip_id": "1", "url": "foreign.pdf", "file_type": "application/pdf"},
		{"trip_id": "1", "url": "documents/private/a.pdf", "file_type": "application/pdf"},
	} {
		if res := callTool(t, session, "tripsy_documents_attach", input); !res.IsError {
			t.Fatal("invalid attachment accepted")
		}
	}
	for _, content := range []string{"invalid base64", ""} {
		if res := callTool(t, session, "tripsy_documents_upload", map[string]any{"trip_id": "1", "filename": "a.pdf", "content_type": "application/pdf", "content_base64": content}); !res.IsError {
			t.Fatal("invalid inline upload accepted")
		}
	}
	if calls != 0 {
		t.Fatal("invalid input reached API")
	}
	res := callTool(t, session, "tripsy_documents_get", map[string]any{"id": "56"})
	if !res.IsError || !strings.Contains(toolText(res), "403") {
		t.Fatal(toolText(res))
	}
}

func TestOversizedInlineDocumentsNeverReachAPI(t *testing.T) {
	client := api.NewClient("https://api.test", "test-token")
	client.HTTPClient = &http.Client{Transport: documentRoundTripper(func(*http.Request) (*http.Response, error) {
		t.Error("oversized upload reached API")
		return nil, fmt.Errorf("unexpected request")
	})}
	s := service{client: client}
	// Check size boundaries directly, without serializing multi-megabyte MCP messages.
	limit := base64.StdEncoding.EncodedLen(maxInlineDocumentBytes)
	// Without padding, limit decodes to one byte too many. Reject limit+1 before decoding.
	for _, length := range []int{limit, limit + 1} {
		_, _, err := s.documentUpload(t.Context(), nil, documentUploadInput{
			attachmentParentInput: attachmentParentInput{TripID: "1"},
			Filename:              "a.pdf",
			ContentType:           "application/pdf",
			ContentBase64:         strings.Repeat("A", length),
		})
		if err == nil || !strings.Contains(err.Error(), "8 MiB") || (length > limit && !strings.Contains(err.Error(), "upload_prepare")) {
			t.Fatalf("encoded length %d: expected size error, got %v", length, err)
		}
	}
}

type documentRoundTripper func(*http.Request) (*http.Response, error)

func (f documentRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestInlineDocumentUploadUsesS3WithoutCredentialsAndOnlyAttachesAfterSuccess(t *testing.T) {
	for _, objectKey := range []string{"documents/private/a.pdf", "custom/private/a.pdf"} {
		for _, statuses := range [][2]int{{200, 200}, {403, 200}, {200, 403}, {200, 503}, {200, 0}} {
			uploadStatus, attachStatus := statuses[0], statuses[1]
			t.Run(fmt.Sprint(statuses)+"/"+objectKey, func(t *testing.T) {
				calls := []string{}
				apiClient := api.NewClient("https://api.test", "test-token")
				apiClient.HTTPClient = &http.Client{Transport: documentRoundTripper(func(r *http.Request) (*http.Response, error) {
					calls = append(calls, r.Method+" "+r.URL.Host+r.URL.Path)
					code, body := 200, `{}`
					if r.URL.Host == "private-docs.s3.amazonaws.com" {
						if r.Header.Get("Authorization") != "" {
							t.Error("Tripsy credentials sent to S3")
						}
						data, _ := io.ReadAll(r.Body)
						if string(data) != "ticket" || r.ContentLength != 6 || r.Method != "PUT" {
							t.Errorf("incorrect uploaded bytes: %q length %d", data, r.ContentLength)
						}
						code = uploadStatus
					} else {
						if r.Header.Get("Authorization") != "Token test-token" {
							t.Error("API auth missing")
						}
						if r.URL.Path == "/v1/storage/uploads" {
							body = `{"upload_url":"https://private-docs.s3.amazonaws.com/documents/private/a.pdf?X-Amz-Signature=test","bucket":"private-docs","visibility":"private","method":"PUT","object_key":"documents/private/a.pdf","upload_token":"receipt","headers":{"Content-Type":"application/pdf","Content-Length":"6"}}`
						} else if r.URL.Path == "/v1/trip/12/documents" {
							var payload map[string]any
							_ = json.NewDecoder(r.Body).Decode(&payload)
							if payload["upload_token"] != "receipt" || payload["url"] != objectKey || payload["title"] != "ticket.pdf" {
								t.Errorf("bad finalization %v", payload)
							}
							if attachStatus == 0 {
								// The API could save the attachment before the reply is lost.
								return nil, fmt.Errorf("lost response: %s", privateDetail)
							}
							code, body = attachStatus, `{"id":56}`
							if code != 200 {
								body = privateDetail
							}
						} else {
							t.Errorf("unexpected API path %s", r.URL)
						}
					}
					body = strings.ReplaceAll(body, "documents/private/a.pdf", objectKey)
					return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
				})}
				server := NewWithClientOptions(apiClient, config.NewStore(t.TempDir()), Options{DisableRawRequest: true})
				session, cleanup := connectInMemory(t, server)
				defer cleanup()
				res := callTool(t, session, "tripsy_documents_upload", map[string]any{"trip_id": "12", "filename": "ticket.pdf", "content_type": "application/pdf", "content_base64": "dGlja2V0"})
				if res.IsError != (uploadStatus != 200 || attachStatus != 200) {
					t.Fatal(toolText(res))
				}
				if uploadStatus != 200 && toolText(res) != "Document upload failed. The document was not attached." {
					t.Fatalf("unexpected upload error: %s", toolText(res))
				}
				if uploadStatus == 200 && attachStatus != 200 {
					if strings.Contains(toolText(res), "No file bytes were uploaded") {
						t.Error("attachment failure incorrectly reported as preparation failure")
					}
					assertNoInternalDetails(t, res)
					var envelope struct {
						Summary string `json:"summary"`
						Data    struct {
							Guidance       string              `json:"guidance"`
							Uploaded       bool                `json:"uploaded"`
							RetryTool      string              `json:"retry_tool"`
							RetryArguments documentAttachInput `json:"retry_arguments"`
						} `json:"data"`
					}
					if err := json.Unmarshal([]byte(toolText(res)), &envelope); err != nil {
						t.Fatal(err)
					}
					recovery := envelope.Data
					if envelope.Summary != "File uploaded. Attachment unconfirmed." ||
						!strings.Contains(recovery.Guidance, "Check the destination") ||
						!strings.Contains(recovery.Guidance, "retry_arguments.url") ||
						!strings.Contains(recovery.Guidance, "only if you confirm it is missing") ||
						!strings.Contains(recovery.Guidance, "Do not upload the bytes again") {
						t.Error("missing guidance to check before retrying attachment")
					}
					structured := structuredMap(t, res)
					if structured["summary"] != envelope.Summary || structured["data"].(map[string]any)["guidance"] != recovery.Guidance {
						t.Error("text and structured recovery instructions differ")
					}
					if !recovery.Uploaded || recovery.RetryTool != "tripsy_documents_attach" || recovery.RetryArguments.UploadToken != "receipt" || recovery.RetryArguments.URL != objectKey || recovery.RetryArguments.TripID != "12" || recovery.RetryArguments.FileType != "application/pdf" {
						t.Fatalf("missing recovery details: %+v", recovery)
					}
				}
				want := []string{"POST api.test/v1/storage/uploads", "PUT private-docs.s3.amazonaws.com/" + objectKey}
				if uploadStatus == 200 {
					want = append(want, "POST api.test/v1/trip/12/documents")
				}
				if !reflect.DeepEqual(calls, want) {
					t.Fatalf("calls=%v want %v", calls, want)
				}
			})
		}
	}
}

func TestDocumentUploadRejectsUntrustedDestinationsAndHeaders(t *testing.T) {
	client := api.NewClient("https://api.test", "secret-token")
	called := false
	client.HTTPClient = &http.Client{Transport: documentRoundTripper(func(r *http.Request) (*http.Response, error) {
		called = true
		return nil, fmt.Errorf("unexpected request")
	})}
	for _, target := range []string{"http://private-docs.s3.amazonaws.com/a?X-Amz-Signature=test", "https://localhost/a?X-Amz-Signature=test", "https://private-docs.s3.amazonaws.com.attacker.test/a?X-Amz-Signature=test", "https://other.s3.amazonaws.com/a?X-Amz-Signature=test", "https://private-docs.s3.amazonaws.com/a"} {
		if err := client.UploadDocumentBytes(context.Background(), target, "private-docs", nil, []byte("ticket")); err == nil {
			t.Fatalf("accepted %s", target)
		}
	}
	target := "https://private-docs.s3.amazonaws.com/a?X-Amz-Signature=test"
	for _, headers := range []map[string]string{{"Authorization": "secret"}, {"x-amz-acl": "public-read"}, {"Content-Length": "1"}} {
		if err := client.UploadDocumentBytes(context.Background(), target, "private-docs", headers, []byte("ticket")); err == nil {
			t.Fatalf("accepted headers %v", headers)
		}
	}
	if called {
		t.Fatal("unsafe upload reached transport")
	}
}

func TestInlineDocumentPreparationFailure(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{})
	for name, body := range map[string]string{
		"unexpected shape": `["` + privateDetail + `"]`,
		"missing receipt":  `{"object_key":"` + privateDetail + `"}`,
		"invalid headers":  `{"object_key":"key","method":"PUT","visibility":"private","upload_token":"` + privateDetail + `","headers":{"x":42}}`,
	} {
		t.Run(name, func(t *testing.T) {
			setHandler(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/v1/storage/uploads" {
					t.Error("request after invalid preparation")
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, body)
			})
			res := callTool(t, session, "tripsy_documents_upload", map[string]any{"trip_id": "1", "filename": "ticket.pdf", "content_type": "application/pdf", "content_base64": "dGlja2V0"})
			assertNoInternalDetails(t, res)
			if !res.IsError || toolText(res) != "Document preparation failed. No file bytes were uploaded." {
				t.Error("missing preparation guidance")
			}
		})
	}
}

func TestDocumentSummaries(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	tools, err := session.ListTools(testContext(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	list := findTool(tools.Tools, "tripsy_documents_list")
	if list == nil || !list.Annotations.ReadOnlyHint || !strings.Contains(toolSchemaString(t, list), "summary_only") {
		t.Fatal("document list missing summary option")
	}
	setHandler(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/trip/12/documents" || r.URL.Query().Has("summary_only") || r.Header.Get("Authorization") != "Token test-token" {
			t.Error("invalid API request")
		}
		if r.URL.Query().Get("page") == "2" {
			io.WriteString(w, `{"results":[{"id":"58","title":{"temp_read_url":"private-upstream-detail"},"file_type":["private-upstream-detail"],"hostings":[]}]}`)
			return
		}
		io.WriteString(w, `{"count":99,"next":"/v2/trip/12/documents?page=2","extra":"private-upstream-detail","results":[{
            "id":9007199254740993,"title":"Rail ticket","file_type":"application/pdf",
            "temp_read_url":"private-upstream-detail","owner":{"id":42},
            "activities":[{"id":13,"notes":"private-upstream-detail"},{"id":"14"}],
            "hostings":[{"id":"15"}],"transportations":[{"id":9007199254740995}]}]}`)
	})
	input := map[string]any{"trip_id": "12", "summary_only": true}
	res := callTool(t, session, "tripsy_documents_list", input)
	assertNoInternalDetails(t, res)
	if res.IsError {
		t.Fatal(toolText(res))
	}
	var want map[string]any
	decoder := json.NewDecoder(strings.NewReader(`{"count":2,"results":[
        {"id":"9007199254740993","title":"Rail ticket","file_type":"application/pdf",
        "activity_ids":["13","14"],"hosting_ids":["15"],"transportation_ids":["9007199254740995"]},
        {"id":"58"}]}`))
	decoder.UseNumber()
	if err := decoder.Decode(&want); err != nil {
		t.Fatal(err)
	}
	if got := structuredMap(t, res)["data"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected summary %#v", got)
	}
	input["summary_only"] = false
	full := callTool(t, session, "tripsy_documents_list", input)
	if full.IsError || !strings.Contains(toolText(full), "temp_read_url") {
		t.Fatal("missing full list")
	}
}

func TestDocumentSummaryScope(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	for _, parent := range []string{"activity", "hosting", "transportation"} {
		setHandler(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v2/trip/12/"+parent+"/34/documents" {
				t.Error("incorrect scope")
			}
			io.WriteString(w, `{"results":[{"id":56,"url":"private-upstream-detail","description":"private-upstream-detail"}]}`)
		})
		res := callTool(t, session, "tripsy_documents_list", map[string]any{"trip_id": "12", "parent_type": parent, "parent_id": "34", "summary_only": true})
		assertNoInternalDetails(t, res)
		if res.IsError {
			t.Fatal(toolText(res))
		}
		rows := structuredMap(t, res)["data"].(map[string]any)["results"]
		if !reflect.DeepEqual(rows, []any{map[string]any{"id": "56", parent + "_ids": []any{"34"}}}) {
			t.Fatal("missing explicit child scope")
		}
	}
}

func TestDocumentSummaryErrors(t *testing.T) {
	session, setHandler := connectTableSession(t, Options{DisableRawRequest: true})
	for name, body := range map[string]string{
		"missing results":  `{"temp_read_url":"private-upstream-detail"}`,
		"object ID":        `{"results":[{"id":{"value":"private-upstream-detail"}}]}`,
		"invalid ID":       `{"results":[{"id":"private-upstream-detail"}]}`,
		"broken relations": `{"results":[{"id":1,"activities":"private-upstream-detail"}]}`,
		"broken parent":    `{"results":[{"id":1,"activities":[{"id":"private-upstream-detail"}]}]}`,
		"forbidden":        privateDetail,
		"dropped":          `{"results":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			setHandler(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("page") != "2" {
					io.WriteString(w, `{"results":[{"id":42,"title":"private-upstream-detail"}],"next":"/v2/trip/12/documents?page=2"}`)
					return
				}
				if name == "forbidden" {
					w.WriteHeader(http.StatusForbidden)
				}
				if name == "dropped" {
					w.Header().Set("Content-Length", "512")
				}
				io.WriteString(w, body)
			})
			res := callTool(t, session, "tripsy_documents_list", map[string]any{"trip_id": "12", "summary_only": true})
			assertNoInternalDetails(t, res)
			if !res.IsError || res.StructuredContent != nil {
				t.Error("expected failure without partial results")
			}
		})
	}
}
