package cli

import (
	"path/filepath"
	"testing"
)

func TestDocumentReceipt(t *testing.T) {
	file := filepath.Join(t.TempDir(), "receipt")
	data := map[string]any{"url": "example.pdf", "file_type": "application/pdf", "title": "Sample", "description": "", "upload_token": "example"}
	if err := saveReceipt(file, "api", "trip", data); err != nil {
		t.Fatal(err)
	}
	if err := saveReceipt(file, "api", "trip", data); err == nil {
		t.Fatal("overwrote receipt")
	}
	if _, err := loadReceipt(file, "api", "other"); err == nil {
		t.Fatal("unexpected parent")
	}
	if _, err := loadReceipt(file, "other", "trip"); err == nil {
		t.Fatal("unexpected base")
	}
	if got, err := loadReceipt(file, "api", "trip"); err != nil || got["title"] != "Sample" {
		t.Fatal("receipt did not round trip")
	}
}
