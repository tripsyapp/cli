package api

import (
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type shortBody struct {
	read, closed bool
}

func (b *shortBody) Read([]byte) (int, error) {
	b.read = true
	return 0, io.ErrUnexpectedEOF
}

func (b *shortBody) Close() error {
	b.closed = true
	return nil
}

func TestDeclaredResponseSize(t *testing.T) {
	// A short body distinguishes a size rejection before reading from a
	// transport failure at the exact limit without allocating 160 MiB.
	const first = `{"results":[1],"next":"/page2"}`
	for _, tc := range []struct {
		name   string
		paged  bool
		length int64
		skip   bool
	}{
		{"single_at_limit", false, maxResponseBytes, false},
		{"single_over", false, maxResponseBytes + 1, true},
		{"page_at_remaining_limit", true, maxListBytes - int64(len(first)), false},
		{"page_over_remaining", true, maxListBytes - int64(len(first)) + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClient("https://api.test", "test")
			body := &shortBody{}
			c.HTTPClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Authorization") != "Token test" {
					t.Error("missing authorization")
				}
				if tc.paged && r.URL.Path == "/page1" {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(first)), ContentLength: int64(len(first))}, nil
				}
				return &http.Response{StatusCode: 200, Body: body, ContentLength: tc.length}, nil
			})
			request := c.Request
			if tc.paged {
				request = c.RequestAllPages
			}
			resp, err := request(t.Context(), http.MethodGet, "/page1", nil, nil)
			if resp != nil || !body.closed || body.read == tc.skip {
				t.Fatalf("response=%v read=%v closed=%v", resp, body.read, body.closed)
			}
			if tc.skip {
				if err == nil || err.Error() != "response size limit exceeded, request fewer fields or a shorter range" {
					t.Fatalf("expected size error, got %v", err)
				}
			} else if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("expected truncated body, got %v", err)
			}
		})
	}
}

func TestResponseLimitFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name, method string
		status       int
		length       int64
		raw          string
	}{
		{"exact", "GET", 200, 3, "[1]"},
		{"understated", "GET", 200, 2, "[10]"},
		{"write", "POST", 200, 4, "[1]"},
		{"head", "HEAD", 200, 400, ""},
		{"error", "GET", 400, 400, "[1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClient("https://api.test", "")
			c.HTTPClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.raw)), ContentLength: tc.length}, nil
			})
			remaining := int64(3)
			resp, err := c.request(t.Context(), tc.method, "/", nil, nil, &remaining)
			if len(tc.raw) > 3 {
				if resp != nil || err == nil || !strings.Contains(err.Error(), "response size limit exceeded") {
					t.Fatalf("expected size error, got %v", err)
				}
				return
			}
			if resp == nil || remaining != 3-int64(len(tc.raw)) {
				t.Fatalf("response=%v remaining=%d err=%v", resp, remaining, err)
			}
			if tc.status >= 400 {
				var apiErr *Error
				if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status || string(apiErr.Raw) != tc.raw {
					t.Fatalf("expected API error and body, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDecodedResponseLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gzip" {
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			defer gz.Close()
			io.WriteString(gz, strings.Repeat("A", 1024))
			return
		}
		w.(http.Flusher).Flush()
		io.WriteString(w, strings.Repeat("A", 1024))
	}))
	defer srv.Close()
	client := NewClient(srv.URL, "")
	for _, path := range []string{"/gzip", "/chunked"} {
		remaining := int64(1023)
		resp, err := client.request(t.Context(), "GET", path, nil, nil, &remaining)
		if resp != nil || err == nil || !strings.Contains(err.Error(), "response size limit exceeded") {
			t.Fatalf("%s: expected size error, got %v", path, err)
		}
	}
}
