package api

import (
	"net/http"
	"net/url"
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
