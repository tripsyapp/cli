package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestBookingEmailMetadataByteBudget(t *testing.T) {
	const page = `{"results":[{"id":9007199254740993,"content":"body","attachments":[{"payload":"bytes","filename":"a"}]}]}`
	client := NewClient("https://example.test", "test")
	client.HTTPClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(page))}, nil
	})
	resp, err := client.WithBookingEmailMetadataOnly().RequestAllPages(t.Context(), "GET", "/", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	row := resp.Data.(map[string]any)["results"].([]any)[0].(map[string]any)
	file := row["attachments"].([]any)[0].(map[string]any)
	if row["id"] != json.Number("9007199254740993") || row["content"] != nil || file["payload"] != nil || file["filename"] != "a" {
		t.Fatal("unexpected projected metadata")
	}
	full, err := client.RequestAllPages(t.Context(), "GET", "/", nil, nil)
	if err != nil || full.Data.(map[string]any)["results"].([]any)[0].(map[string]any)["content"] != "body" {
		t.Fatalf("full list lost content: %v", err)
	}
	client = client.WithBookingEmailMetadataOnly()
	remaining := int64(len(page)*2 - 1)
	if _, err := client.request(t.Context(), "GET", "/", nil, nil, &remaining); err != nil || remaining != int64(len(page)-1) {
		t.Fatalf("remaining=%d err=%v", remaining, err)
	}
	if page, err := client.request(t.Context(), "GET", "/", nil, nil, &remaining); page != nil || err != ErrResponseSizeLimit {
		t.Fatalf("expected size limit, got %v", err)
	}
}
