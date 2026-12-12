package cli

import (
	"encoding/json"
	"errors"
	"os"
)

type documentReceipt struct {
	Base    string
	Path    string
	Payload map[string]any
}

func saveReceipt(file, base, path string, payload map[string]any) error {
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(documentReceipt{base, path, payload})
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func loadReceipt(file, base, path string) (map[string]any, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var r documentReceipt
	if json.Unmarshal(raw, &r) != nil || r.Base != base || r.Path != path {
		return nil, errors.New("invalid receipt for this destination")
	}
	payload := map[string]any{}
	for _, key := range []string{"url", "file_type", "title", "description", "upload_token"} {
		value, ok := r.Payload[key].(string)
		if !ok || (value == "" && key != "description") {
			return nil, errors.New("invalid upload receipt")
		}
		payload[key] = value
	}
	return payload, nil
}
