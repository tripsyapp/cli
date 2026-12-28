package api

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRequestSharesDecodedByteBudget(t *testing.T) {
	c := NewClient("https://api.test", "")
	c.HTTPClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return jsonResponse(200, []int{1}), nil })
	remaining := int64(5)
	if _, err := c.request(t.Context(), "GET", "/", nil, nil, &remaining); err != nil || remaining != 2 {
		t.Fatalf("remaining=%d err=%v", remaining, err)
	}
	if resp, err := c.request(t.Context(), "GET", "/", nil, nil, &remaining); err == nil || resp != nil {
		t.Error("expected limit error without partial data")
	}
}

func TestAPIRedirectOrigin(t *testing.T) {
	origin := &http.Request{URL: &url.URL{Scheme: "https", Host: "api.test"}}
	for _, host := range []string{"api.test", "other.test"} {
		req := &http.Request{URL: &url.URL{Scheme: "https", Host: host, Path: "/next"}}
		if err := checkRedirect(req, []*http.Request{origin}); (err == nil) != (host == "api.test") {
			t.Error(host, err)
		}
	}
}

func TestDiscardErrorBodyRespectsLimit(t *testing.T) {
	for _, limit := range []int64{16, maxListBytes} {
		client := NewClient("https://api.test", "test").WithoutErrorBody()
		body := strings.NewReader(strings.Repeat("x", 2<<20))
		client.HTTPClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(body)}, nil
		})
		remaining := limit
		resp, err := client.request(t.Context(), http.MethodGet, "/", nil, nil, &remaining)
		apiErr, ok := err.(*Error)
		if !ok || apiErr.StatusCode != http.StatusServiceUnavailable || resp != nil || remaining != limit {
			t.Errorf("unexpected oversized error with limit %d", limit)
		}
		if read := body.Size() - int64(body.Len()); read != min(limit, 1<<20)+1 {
			t.Errorf("read %d bytes with limit %d", read, limit)
		}
	}
}
