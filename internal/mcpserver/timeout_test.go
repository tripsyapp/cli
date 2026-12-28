package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/api"
)

func TestToolTimeoutGuidance(t *testing.T) {
	const guidance = "Tripsy request timed out. If you requested a change, check whether it was applied before retrying."
	for _, tc := range []struct {
		name    string
		failure error
		want    string
	}{
		{"deadline", fmt.Errorf("%s: %w", privateDetail, context.DeadlineExceeded), guidance},
		{"dropped reply", fmt.Errorf("%s: %w", privateDetail, io.ErrUnexpectedEOF), "Tripsy request failed"},
		{"canceled", fmt.Errorf("%s: %w", privateDetail, context.Canceled), "Tripsy request failed"},
		{"lookalike", errors.New(privateDetail + ": context deadline exceeded"), "Tripsy request failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := api.NewClient("https://"+privateDetail+".test", "test-token")
			client.HTTPClient = &http.Client{Transport: documentRoundTripper(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method == "POST" {
					// The server may save a write before its response is lost.
					if n, err := io.Copy(io.Discard, r.Body); err != nil || n == 0 {
						t.Error("missing write body")
					}
				}
				return nil, tc.failure
			})}
			session, cleanup := connectInMemory(t, NewWithClientOptions(client, nil, Options{DisableRawRequest: true}))
			defer cleanup()
			for _, tool := range []struct {
				name string
				args map[string]any
			}{
				{"tripsy_me_show", map[string]any{}},
				{"tripsy_trips_create", map[string]any{"name": "Trip"}},
			} {
				calls = 0
				res := callTool(t, session, tool.name, tool.args)
				assertNoInternalDetails(t, res)
				if calls != 1 || !res.IsError || res.StructuredContent != nil || toolText(res) != tc.want {
					t.Errorf("unexpected %s error or retry", tool.name)
				}
			}
		})
	}
}

func TestToolTimeoutPreservesHTTPStatus(t *testing.T) {
	for _, code := range []int{401, 408, 429, 503} {
		status := &api.Error{StatusCode: code, Raw: []byte(privateDetail)}
		wrapped := fmt.Errorf("%s: %w", privateDetail, status)
		for _, err := range []error{status, wrapped, errors.Join(context.DeadlineExceeded, wrapped)} {
			if got := publicToolError(err).Error(); got != fmt.Sprintf("Tripsy API returned HTTP %d", code) {
				t.Errorf("lost HTTP %d or exposed internal details", code)
			}
		}
	}
}
