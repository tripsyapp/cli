package api

import (
	"net/http"
	"reflect"
	"testing"
)

func TestTerminalPageCompatibility(t *testing.T) {
	for name, body := range map[string]any{
		"omitted":     map[string]any{"results": []any{"row"}},
		"null":        map[string]any{"results": []any{}, "next": nil},
		"empty":       map[string]any{"results": []any{}, "next": ""},
		"unpaginated": map[string]any{"name": "example"},
		"array":       []any{"row"},
	} {
		t.Run(name, func(t *testing.T) {
			client := NewClient("https://api.test", "test-token")
			client.HTTPClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return jsonResponse(http.StatusOK, body), nil
			})}
			resp, err := client.RequestAllPages(t.Context(), http.MethodGet, "/items", nil, nil)
			if err != nil || !reflect.DeepEqual(resp.Data, body) {
				t.Error("changed a terminal response")
			}
		})
	}
}

func TestSingleRequestDoesNotInterpretNext(t *testing.T) {
	body := map[string]any{"results": []any{"row"}, "next": true}
	client := NewClient("https://api.test", "test-token")
	client.HTTPClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, body), nil
	})}
	resp, err := client.Request(t.Context(), http.MethodGet, "/items", nil, nil)
	if err != nil || !reflect.DeepEqual(resp.Data, body) {
		t.Error("changed single-request response")
	}
}
