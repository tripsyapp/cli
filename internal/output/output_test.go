package output

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

func TestRenderJSONEnvelope(t *testing.T) {
	var out bytes.Buffer
	err := Render(&out, Options{JSON: true}, Result{
		Data:    map[string]any{"id": 42},
		Summary: "created",
		Breadcrumbs: []Breadcrumb{
			{Action: "show", Cmd: "tripsy trips show 42"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var envelope map[string]any
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"ok":          true,
		"data":        map[string]any{"id": float64(42)},
		"summary":     "created",
		"breadcrumbs": []any{map[string]any{"action": "show", "cmd": "tripsy trips show 42"}},
	}
	if !reflect.DeepEqual(envelope, want) {
		t.Fatalf("envelope = %v, want %v", envelope, want)
	}
}

func TestRenderQuietWritesRawData(t *testing.T) {
	var out bytes.Buffer
	if err := Render(&out, Options{Quiet: true}, Result{Data: map[string]any{"id": 42}, Summary: "ignored"}); err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(out.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if len(data) != 1 || data["id"] != float64(42) {
		t.Fatalf("quiet output = %s, want raw data", out.String())
	}
}

func TestRenderHumanAddsTrailingNewline(t *testing.T) {
	var out bytes.Buffer
	if err := Render(&out, Options{IsTerminal: true}, Result{Human: "Hello"}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "Hello\n" {
		t.Fatalf("human output = %q, want trailing newline", out.String())
	}
}

func TestRenderErrorJSONEnvelope(t *testing.T) {
	var out bytes.Buffer
	if err := RenderError(&out, Options{JSON: true}, "bad token"); err != nil {
		t.Fatal(err)
	}

	var envelope map[string]any
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope) != 2 || envelope["ok"] != false || envelope["error"] != "bad token" {
		t.Fatalf("unexpected error envelope: %v", envelope)
	}
}

func TestRenderFormatsOnlyTerminalOutput(t *testing.T) {
	var out bytes.Buffer
	calls := 0
	result := Result{Data: 42, FormatHuman: func() string { calls++; return "formatted" }}
	for _, opts := range []Options{{}, {JSON: true, IsTerminal: true}, {Quiet: true, IsTerminal: true}} {
		if err := Render(&out, opts, result); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 0 {
		t.Fatal("unexpected terminal formatting")
	}
	out.Reset()
	if err := Render(&out, Options{IsTerminal: true}, result); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || out.String() != "formatted\n" {
		t.Fatalf("calls=%d output=%q", calls, out.String())
	}
}
