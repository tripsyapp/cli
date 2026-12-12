package api

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestUploadFileStreamsSignedContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample")
	if err := os.WriteFile(path, []byte("sample"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := NewClient("", "")
	for _, status := range []int{200, 307, 400} {
		client.HTTPClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			data, err := io.ReadAll(r.Body)
			if err != nil || string(data) != "sample" || r.ContentLength != 6 || r.Method != "PUT" {
				t.Error("unexpected upload")
			}
			return jsonResponse(status, nil), nil
		})
		err := client.UploadFile(t.Context(), "https://example.s3.amazonaws.com/file?X-Amz-Signature=example", "example", map[string]string{"Content-Length": "6"}, path)
		if (err == nil) != (status == 200) {
			t.Errorf("status %d error %v", status, err)
		}
	}
}
