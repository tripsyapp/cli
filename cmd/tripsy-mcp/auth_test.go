package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/config"
	"github.com/tripsyapp/cli/v2/internal/mcpserver"
)

const testResourceMetadataURL = "https://mcp.test/.well-known/oauth-protected-resource"

func TestAnonymousMCPDiscoveryThenAuthenticatedCalls(t *testing.T) {
	for _, tt := range []struct {
		stateless bool
		version   string
	}{
		{stateless: false, version: "2025-11-25"},
		{stateless: true, version: "2025-11-25"},
		{stateless: true, version: "2026-07-28"},
	} {
		for _, path := range []string{"/", "/mcp"} {
			t.Run(fmt.Sprintf("%s/stateless=%t%s", tt.version, tt.stateless, path), func(t *testing.T) {
				var mu sync.Mutex
				var authorizations []string
				apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					defer mu.Unlock()
					authorizations = append(authorizations, r.Header.Get("Authorization"))
					if r.URL.Path != "/v1/me" {
						t.Errorf("unexpected API path %q", r.URL.Path)
					}
					user := strings.TrimPrefix(r.Header.Get("Authorization"), "Token ")
					if user != "alice" && user != "bob" {
						http.Error(w, "invalid token", http.StatusUnauthorized)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprintf(w, `{"id":%q}`, user)
				}))
				defer apiServer.Close()
				hosted := newDiscoveryTestServer(t, apiServer.URL, tt.stateless)
				defer hosted.Close()

				transport := &switchableBearerTransport{}
				client := mcp.NewClient(&mcp.Implementation{Name: "discovery-test", Version: "test"}, nil)
				// Leave standalone SSE enabled, as it is for ordinary SDK clients.
				session, err := client.Connect(testContext(t), &mcp.StreamableClientTransport{
					Endpoint:   hosted.URL + path,
					HTTPClient: &http.Client{Transport: transport},
				}, &mcp.ClientSessionOptions{ProtocolVersion: tt.version})
				if err != nil {
					t.Fatalf("anonymous Connect: %v", err)
				}
				defer session.Close()
				caps := session.InitializeResult().Capabilities
				if caps.Tools == nil || caps.Tools.ListChanged {
					t.Fatalf("expected a static tool catalog, got %+v", caps.Tools)
				}
				tools, err := session.ListTools(testContext(t), nil)
				if err != nil {
					t.Fatalf("anonymous ListTools: %v", err)
				}
				if findTool(tools.Tools, "tripsy_trips_create") == nil || findTool(tools.Tools, "tripsy_raw_request") != nil {
					t.Fatal("unexpected public tool catalog")
				}
				if session.InitializeResult().ProtocolVersion != tt.version {
					t.Fatalf("negotiated %q, want %q", session.InitializeResult().ProtocolVersion, tt.version)
				}
				wantPosts := int64(1)
				if tt.version == "2026-07-28" {
					if tools.TTLMs != 60_000 || tools.CacheScope != "private" {
						t.Fatalf("unexpected tool catalog caching hints: %+v", tools.Cacheable)
					}
					wantPosts = 0
				} else if tools.TTLMs != 0 {
					t.Fatalf("unexpected legacy TTL %d", tools.TTLMs)
				}
				before := transport.posts.Load()
				repeated, err := session.ListTools(testContext(t), nil)
				if err != nil || len(repeated.Tools) != len(tools.Tools) {
					t.Fatalf("repeat ListTools failed or returned another catalog: %v", err)
				}
				if got := transport.posts.Load() - before; got != wantPosts {
					t.Fatalf("repeat ListTools made %d POSTs, want %d", got, wantPosts)
				}
				if tt.version == "2025-11-25" {
					if err := session.Ping(testContext(t), nil); err != nil {
						t.Fatalf("anonymous Ping: %v", err)
					}
				}
				mu.Lock()
				discoveryAPICalls := len(authorizations)
				mu.Unlock()
				if discoveryAPICalls != 0 {
					t.Fatalf("anonymous discovery made %d API requests", discoveryAPICalls)
				}

				for _, user := range []string{"alice", "bob", "alice"} {
					transport.token.Store(user)
					result, err := session.CallTool(testContext(t), &mcp.CallToolParams{Name: "tripsy_me_show"})
					if err != nil {
						t.Fatalf("CallTool as %s: %v", user, err)
					}
					encoded, err := json.Marshal(result.StructuredContent)
					if err != nil || result.IsError || !strings.Contains(string(encoded), `"id":"`+user+`"`) {
						t.Fatalf("CallTool as %s returned %+v (marshal: %v)", user, result, err)
					}
				}
				mu.Lock()
				defer mu.Unlock()
				want := "Token alice,Token alice,Token bob,Token bob,Token alice,Token alice"
				if got := strings.Join(authorizations, ","); got != want {
					t.Fatalf("API authorizations = %q, want %q", got, want)
				}
			})
		}
	}
}

// Clients that cached an earlier capability announcement may still ask to listen.
func TestStaticToolSubscriptionCompletes(t *testing.T) {
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"alice"}`)
	}))
	defer apiServer.Close()
	hosted := newDiscoveryTestServer(t, apiServer.URL, true)
	defer hosted.Close()

	const body = `{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{
        "_meta":{
            "io.modelcontextprotocol/protocolVersion":"2026-07-28",
            "io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},
            "io.modelcontextprotocol/clientCapabilities":{}
        },
        "notifications":{"toolsListChanged":true}
    }}`
	req, err := http.NewRequestWithContext(testContext(t), http.MethodPost, hosted.URL+"/", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer alice")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "subscriptions/listen")
	res, err := hosted.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("subscription did not complete: %v, received %s", err, data)
	}
	if res.StatusCode != http.StatusOK || !strings.Contains(string(data), `"result":`) || strings.Contains(string(data), `"toolsListChanged":true`) {
		t.Fatalf("unexpected subscription response: HTTP %d, %s", res.StatusCode, data)
	}
}

func TestMCPRechecksRevokedTokens(t *testing.T) {
	for _, mode := range []string{"tripsy", "oauth", "hosted-tripsy"} {
		t.Run(mode, func(t *testing.T) {
			var status atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Only the expected endpoint recognizes the credential.
				if (r.URL.Path == "/userinfo") != (mode == "oauth") {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(int(status.Load()))
				_, _ = io.WriteString(w, `{"id":42,"sub":"user-42"}`)
			}))
			defer upstream.Close()

			verify := mcpserver.BearerTokenVerifier(upstream.URL)
			if mode != "tripsy" {
				verify = mcpserver.HostedTokenVerifier(upstream.URL, upstream.URL+"/userinfo")
			}
			protected := requireMCPBearerToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}), verify, &auth.RequireBearerTokenOptions{})
			check := func(upstreamStatus, want int) {
				t.Helper()
				status.Store(int32(upstreamStatus))
				req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
				req.Header.Set("Authorization", "Bearer example")
				rec := httptest.NewRecorder()
				protected.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Errorf("upstream %d: MCP returned %d, want %d", upstreamStatus, rec.Code, want)
				}
			}
			check(http.StatusOK, http.StatusNoContent)
			check(http.StatusUnauthorized, http.StatusUnauthorized)
			check(http.StatusOK, http.StatusNoContent)
			check(http.StatusForbidden, http.StatusUnauthorized)
			check(http.StatusOK, http.StatusNoContent)
			check(http.StatusServiceUnavailable, http.StatusInternalServerError)
			check(http.StatusOK, http.StatusNoContent)
		})
	}
}

func TestAnonymousMCPRequestsCannotInvokeTools(t *testing.T) {
	var apiCalls atomic.Int32
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		apiCalls.Add(1)
		http.Error(w, "invalid token", http.StatusUnauthorized)
	}))
	defer apiServer.Close()
	hosted := newDiscoveryTestServer(t, apiServer.URL, true)
	defer hosted.Close()

	tests := []struct {
		name, method, body, authorization string
		status                            int
	}{
		{name: "profile call", body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tripsy_me_show"}}`},
		{name: "status call", body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tripsy_status"}}`},
		{name: "guidance call", body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tripsy_itinerary_guidance"}}`},
		{name: "mixed case method", body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","METHOD":"tools/list","params":{"name":"tripsy_status"}}`},
		{name: "duplicate method", body: `{"jsonrpc":"2.0","id":1,"method":"tools/list","method":"tools/call","params":{"name":"tripsy_status"}}`},
		{name: "mixed batch", body: `[{"jsonrpc":"2.0","id":1,"method":"tools/list"},{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"tripsy_status"}}]`},
		{name: "discovery batch", body: `[{"jsonrpc":"2.0","id":1,"method":"tools/list"}]`},
		{name: "unknown method", body: `{"jsonrpc":"2.0","id":1,"method":"future/method"}`},
		{name: "malformed JSON", body: `{`},
		{name: "empty body"},
		{name: "oversized discovery", body: `{"jsonrpc":"2.0","id":1,"method":"tools/list","padding":"` + strings.Repeat("x", 64<<10) + `"}`},
		{name: "SSE probe", method: http.MethodGet, status: http.StatusMethodNotAllowed},
		{name: "session deletion", method: http.MethodDelete},
		{name: "malformed authorization", body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, authorization: "Basic invalid"},
	}
	for _, path := range []string{"/", "/mcp"} {
		for _, tt := range tests {
			t.Run(path+"/"+tt.name, func(t *testing.T) {
				res := sendDiscoveryTestRequest(t, testContext(t), hosted.URL+path, tt.method, tt.body, tt.authorization)
				defer res.Body.Close()
				wantStatus := tt.status
				if wantStatus == 0 {
					wantStatus = http.StatusUnauthorized
				}
				if res.StatusCode != wantStatus {
					body, _ := io.ReadAll(res.Body)
					t.Fatalf("status = %d, want %d: %s", res.StatusCode, wantStatus, body)
				}
				if wantStatus == http.StatusUnauthorized && !strings.Contains(res.Header.Get("WWW-Authenticate"), testResourceMetadataURL) {
					t.Fatalf("missing OAuth challenge: %v", res.Header)
				}
				if wantStatus == http.StatusMethodNotAllowed && res.Header.Get("Allow") != "POST" {
					t.Fatalf("Allow = %q, want POST", res.Header.Get("Allow"))
				}
			})
		}
	}
	if got := apiCalls.Load(); got != 0 {
		t.Fatalf("unauthorized requests made %d API calls", got)
	}
	for _, path := range []string{"/", "/mcp"} {
		res := sendDiscoveryTestRequest(t, testContext(t), hosted.URL+path, http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, "Bearer invalid")
		_ = res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized || !strings.Contains(res.Header.Get("WWW-Authenticate"), testResourceMetadataURL) {
			t.Fatalf("invalid supplied discovery token: status %d, headers %v", res.StatusCode, res.Header)
		}
	}
	if got := apiCalls.Load(); got != 2 {
		t.Fatalf("invalid supplied tokens made %d API calls, want 2", got)
	}
}

func TestHTTPAcceptsMaximumInlineDocument(t *testing.T) {
	const size = 8 << 20
	var prepared atomic.Bool
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/me":
			_, _ = io.WriteString(w, `{"id":"test-user"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/storage/uploads":
			var request struct {
				ContentLength int64 `json:"content_length"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.ContentLength != size {
				t.Errorf("upload prepare size = %d, want %d (decode error: %v)", request.ContentLength, size, err)
			}
			prepared.Store(true)
			http.Error(w, "test stops before uploading bytes", http.StatusUnprocessableEntity)
		default:
			t.Errorf("unexpected API request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer apiServer.Close()
	hosted := newDiscoveryTestServer(t, apiServer.URL, true)
	defer hosted.Close()

	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tripsy_documents_upload","arguments":{"trip_id":"12","filename":"file.pdf","content_type":"application/pdf","content_base64":"%s"}}}`, base64.StdEncoding.EncodeToString(make([]byte, size)))
	// Race instrumentation can take longer to process 8 MiB than the short
	// discovery timeout. Bound this request by the test lifetime instead.
	res := sendDiscoveryTestRequest(t, t.Context(), hosted.URL+"/mcp", http.MethodPost, body, "Bearer test-token")
	defer res.Body.Close()
	// An SSE keepalive can flush HTTP 200 before the upload tool has run.
	reply, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || !prepared.Load() {
		t.Fatalf("inline document request: HTTP %d, reached upload prepare: %t", res.StatusCode, prepared.Load())
	}
	if !strings.Contains(string(reply), "Tripsy API returned HTTP 422") || strings.Contains(string(reply), "test stops before uploading bytes") {
		t.Error("unexpected upload preparation error response")
	}
}

func newDiscoveryTestServer(t *testing.T, apiBase string, stateless bool) *httptest.Server {
	t.Helper()
	server := mcpserver.NewWithClientOptions(api.NewClient(apiBase, ""), config.NewStore(t.TempDir()), mcpserver.Options{DisableRawRequest: true, RequestTokenOnly: true})
	handler := newMCPHTTPHandler(server, stateless, false, nil)
	protected := requireMCPBearerToken(handler, mcpserver.BearerTokenVerifier(apiBase), &auth.RequireBearerTokenOptions{ResourceMetadataURL: testResourceMetadataURL})
	mux := http.NewServeMux()
	if _, err := registerMCPHTTPHandlers(mux, "/mcp", protected); err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(mux)
}

func sendDiscoveryTestRequest(t *testing.T, ctx context.Context, endpoint, method, body, authorization string) *http.Response {
	t.Helper()
	if method == "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

type switchableBearerTransport struct {
	posts atomic.Int64
	token atomic.Value
}

func (transport *switchableBearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodPost {
		transport.posts.Add(1)
	}
	req = req.Clone(req.Context())
	if token, ok := transport.token.Load().(string); ok && token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return http.DefaultTransport.RoundTrip(req)
}

func TestMCPAuthenticationErrorDisclosure(t *testing.T) {
	const private = "private-upstream-detail"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, private, http.StatusServiceUnavailable)
	}))
	defer upstream.Close()
	failure := func(cause error) auth.TokenVerifier {
		return func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
			return nil, fmt.Errorf("%s: %w", private, cause)
		}
	}
	for _, tt := range []struct {
		name   string
		verify auth.TokenVerifier
		status int
		body   string
	}{
		{"Tripsy", mcpserver.BearerTokenVerifier(upstream.URL), 500, "token verification failed"},
		{"OAuth", mcpserver.HostedTokenVerifier(upstream.URL, upstream.URL), 500, "token verification failed"},
		{"transport", failure(io.ErrUnexpectedEOF), 500, "token verification failed"},
		{"rejected", failure(auth.ErrInvalidToken), 401, "invalid token"},
		{"protocol", failure(auth.ErrOAuth), 400, "oauth error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			handler := requireMCPBearerToken(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				t.Fatal("verification failure reached MCP handler")
			}), tt.verify, &auth.RequireBearerTokenOptions{ResourceMetadataURL: testResourceMetadataURL})
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			req.Header.Set("Authorization", "Bearer example")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != tt.status || strings.TrimSpace(w.Body.String()) != tt.body || strings.Contains(fmt.Sprint(w.Header()), private) {
				t.Fatalf("unexpected response: %d %v %q", w.Code, w.Header(), w.Body.String())
			}
			if tt.status == 401 {
				challenge := w.Header().Get("WWW-Authenticate")
				if !strings.Contains(challenge, "invalid_token") || !strings.Contains(challenge, testResourceMetadataURL) {
					t.Fatalf("missing bearer challenge: %s", challenge)
				}
			}
		})
	}
}

// Cancel the HTTP context while the upstream operation is in progress.
// Typed reads can stop. Writes and raw requests keep their existing lifetimes.
func TestStatelessDisconnect(t *testing.T) {
	for _, version := range []string{"2025-11-25", "2026-07-28"} {
		for _, tc := range []struct {
			name, args, method string
			cancelRead         bool
		}{
			{"tripsy_activities_list", `{"trip_id":"42"}`, "GET", true},
			{"tripsy_trips_list", `{}`, "GET", true},
			{"tripsy_status", `{"verbose":true}`, "GET", true},
			{"tripsy_emails_show", `{"id":"7","trip_id":"42"}`, "GET", true},
			{"tripsy_me_update", `{"data":{"name":"Example"}}`, "PATCH", false},
			{"tripsy_raw_request", `{"method":"GET","path":"/v1/trips/42"}`, "GET", false},
		} {
			t.Run(version+"/"+tc.name, func(t *testing.T) {
				ctx, disconnect := context.WithCancel(testContext(t))
				defer disconnect()
				completed := make(chan bool, 1)
				var profileCalls atomic.Int32
				apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					// Status checks the profile again after token verification.
					if r.Method == http.MethodGet && r.URL.Path == "/v1/me" && (tc.name != "tripsy_status" || profileCalls.Add(1) == 1) {
						io.WriteString(w, `{"id":42}`)
						return
					}
					if tc.method != r.Method {
						t.Errorf("unexpected upstream method %q", r.Method)
					}
					_, _ = io.Copy(io.Discard, r.Body)
					if tc.name == "tripsy_emails_show" {
						// Cancel while the API response body is streaming.
						io.WriteString(w, `{"id":7,"attachments":[`)
						w.(http.Flusher).Flush()
					}
					disconnect()
					wait := 2 * time.Second
					if !tc.cancelRead {
						wait = 50 * time.Millisecond
					}
					select {
					case <-r.Context().Done():
						completed <- tc.cancelRead
					case <-time.After(wait):
						_, _ = io.WriteString(w, `{"id":42}`)
						completed <- !tc.cancelRead
					}
				}))
				defer apiServer.Close()
				server := mcpserver.NewWithClientOptions(api.NewClient(apiServer.URL, ""), config.NewStore(t.TempDir()), mcpserver.Options{})
				handler := newMCPHTTPHandler(server, true, false, nil)
				hosted := requireMCPBearerToken(handler, mcpserver.BearerTokenVerifier(apiServer.URL), nil)
				meta := ""
				if version == "2026-07-28" {
					meta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}},`
				}
				body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{%s"name":%q,"arguments":%s}}`, meta, tc.name, tc.args)
				req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp", strings.NewReader(body))
				req.Header.Set("Authorization", "Bearer example")
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json, text/event-stream")
				req.Header.Set("Mcp-Protocol-Version", version)
				req.Header.Set("Mcp-Method", "tools/call")
				req.Header.Set("Mcp-Name", tc.name)
				reply := httptest.NewRecorder()
				hosted.ServeHTTP(reply, req)
				select {
				case ok := <-completed:
					if !ok {
						t.Fatalf("unexpected upstream cancellation behavior for %s", tc.name)
					}
				case <-time.After(time.Second):
					t.Fatalf("no upstream request for %s, got %d: %s", tc.name, reply.Code, reply.Body)
				}
			})
		}
	}
}
