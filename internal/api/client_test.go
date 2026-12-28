package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestRequestSendsTokenAndParsesJSON(t *testing.T) {
	client := NewClient("https://api.test", "test-token")
	client.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if got, want := r.Header.Get("Authorization"), "Token test-token"; got != want {
			t.Fatalf("Authorization = %q, want %q", got, want)
		}
		if got, want := r.URL.Path, "/v1/me"; got != want {
			t.Fatalf("path = %q, want %q", got, want)
		}
		return jsonResponse(http.StatusOK, map[string]any{"id": 1, "name": "Test User"}), nil
	})}

	resp, err := client.Request(context.Background(), "GET", "/v1/me", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	data := resp.Data.(map[string]any)
	if data["name"] != "Test User" {
		t.Fatalf("name = %v, want Test User", data["name"])
	}
}

func TestRequestCanSendBearerToken(t *testing.T) {
	client := NewClient("https://api.test", "oauth-token")
	client.AuthScheme = "Bearer"
	var headers []string
	client.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		headers = append(headers, r.Header.Get("Authorization"))
		return jsonResponse(http.StatusOK, map[string]any{"ok": true}), nil
	})}

	if _, err := client.Request(context.Background(), "GET", "/v1/me", nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(headers) != 1 || headers[0] != "Bearer oauth-token" {
		t.Fatalf("expected one authorized request, got %q", headers)
	}
}

func TestRequestReturnsAPIError(t *testing.T) {
	client := NewClient("https://api.test", "bad")
	client.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusUnauthorized, map[string]any{"detail": "bad token"}), nil
	})}

	_, err := client.Request(context.Background(), "GET", "/v1/me", nil, nil)
	apiErr, ok := err.(*Error)
	if !ok {
		t.Fatalf("err = %T, want *Error", err)
	}
	if apiErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", apiErr.StatusCode, http.StatusUnauthorized)
	}
}

func TestRequestAllPagesFollowsPaginationAndCombinesResults(t *testing.T) {
	var paths []string
	client := NewClient("https://api.test", "test-token")
	client.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.RequestURI())
		switch r.URL.RequestURI() {
		case "/v2/trips/?updatedSince=2026-05-01T00%3A00%3A00Z":
			return jsonResponse(http.StatusOK, map[string]any{
				"count":    2,
				"next":     "https://api.test/v2/trips/?page=2",
				"previous": nil,
				"results":  []any{map[string]any{"id": 1}},
			}), nil
		case "/v2/trips/?page=2":
			return jsonResponse(http.StatusOK, map[string]any{
				"count":    2,
				"next":     nil,
				"previous": "https://api.test/v2/trips/",
				"results":  []any{map[string]any{"id": 2}},
			}), nil
		default:
			t.Fatalf("unexpected request URI: %s", r.URL.RequestURI())
			return nil, nil
		}
	})}

	query := make(url.Values)
	query.Set("updatedSince", "2026-05-01T00:00:00Z")
	resp, err := client.RequestAllPages(context.Background(), "GET", "/v2/trips/", query, nil)
	if err != nil {
		t.Fatal(err)
	}
	root := resp.Data.(map[string]any)
	items := root["results"].([]any)
	if len(items) != 2 {
		t.Fatalf("results len = %d, want 2", len(items))
	}
	if root["next"] != nil {
		t.Fatalf("next = %v, want nil after aggregation", root["next"])
	}
	if got, want := strings.Join(paths, ","), "/v2/trips/?updatedSince=2026-05-01T00%3A00%3A00Z,/v2/trips/?page=2"; got != want {
		t.Fatalf("paths = %s, want %s", got, want)
	}
}

func TestListLimits(t *testing.T) {
	client := NewClient("https://api.test", "test-token")
	calls := 0
	client.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(http.StatusOK, map[string]any{"results": []any{}, "next": "/more?page=" + strconv.Itoa(calls+1)}), nil
	})}
	remaining := int64(1)
	if resp, err := client.request(t.Context(), http.MethodGet, "/trips", nil, nil, &remaining); err != ErrResponseSizeLimit || resp != nil {
		t.Fatalf("response size limit: response %v, error %v", resp, err)
	}
	calls = 0
	if resp, err := client.RequestAllPages(t.Context(), http.MethodGet, "/trips", nil, nil); err != ErrPageLimit || resp != nil || calls != maxListPages {
		t.Fatalf("page limit: response %v, error %v after %d calls", resp, err, calls)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func jsonResponse(status int, body any) *http.Response {
	encoded, _ := json.Marshal(body)
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(string(encoded))),
	}
}

func TestPaginationRejectsForeignOriginBeforeSendingToken(t *testing.T) {
	for _, target := range []string{"https://foreign.test/page", "http://api.test/page", "https://user@api.test/page", "https://api.test:8443/page"} {
		client := NewClient("https://api.test", "secret-token")
		calls := 0
		client.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			return jsonResponse(http.StatusOK, map[string]any{"results": []any{}, "next": target}), nil
		})}
		if _, err := client.RequestAllPages(context.Background(), "GET", "/v2/trips", nil, nil); err == nil {
			t.Fatalf("allowed foreign pagination URL %s", target)
		}
		if calls != 1 {
			t.Fatalf("sent credentials to pagination URL %s", target)
		}
	}
}

func TestRequestRejectsSubscriptionUpdatesBeforeSending(t *testing.T) {
	client := NewClient("https://api.test", "test-token")
	client.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatal("subscription update reached the API")
		return nil, nil
	})}
	for _, body := range []any{
		map[string]any{"is_premium": true},
		map[string]any{"is_premium": false, "name": "Test"},
		map[string]any{"premium_expiration_date": nil},
		`{"is_premium":true}`,
		[]byte(`{"is_premium":false}`),
		json.RawMessage(`{"\u0069s_premium":true}`),
	} {
		if _, err := client.Request(context.Background(), "PATCH", "/v1/me", nil, body); err == nil || !strings.Contains(err.Error(), "subscription status") {
			t.Fatalf("body %v: error = %v, want subscription rejection", body, err)
		}
	}
}
