package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/output"
)

func TestBookingEmailShowTerminal(t *testing.T) {
	const raw = `{"id":9007199254740993,"content":"Hôtel <p>Booking confirmed</p>","payload":"other","attachments":[{"filename":"ticket.pdf","binary":true,"payload":"private"},{"filename":"ticket.txt","payload":"private"},{"payload":null},{"payload":""},{"filename":"missing"}]}`
	var email any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&email); err != nil {
		t.Fatal(err)
	}
	before, err := json.Marshal(email)
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if err := writeBookingEmail(&got, email); err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(email)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("original email modified")
	}
	var original bytes.Buffer
	if err := output.Render(&original, output.Options{IsTerminal: true}, output.Result{Data: email}); err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(original.String(), "private", "[attachment omitted. Use --json for the original]")
	if got.String() != want {
		t.Fatalf("unexpected terminal JSON %q", got.String())
	}
}

type emailWriteCounter struct {
	calls int
	data  bytes.Buffer
}

func (c *emailWriteCounter) Write(p []byte) (int, error) {
	c.calls++
	return c.data.Write(p)
}

func TestBookingEmailTerminalControls(t *testing.T) {
	body := strings.Repeat("A\x1b\a\u007f\u009b\u202e\u2069", 8192)
	var out emailWriteCounter
	if err := writeBookingEmail(&out, map[string]any{"content": body}); err != nil {
		t.Fatal(err)
	}
	if out.calls != 1 || strings.ContainsAny(out.data.String(), "\x1b\a\u007f\u009b\u202e\u2069") {
		t.Fatal("expected one escaped terminal write")
	}
	var got map[string]string
	if err := json.Unmarshal(out.data.Bytes(), &got); err != nil || got["content"] != body {
		t.Fatal("escaped JSON changed decoded content")
	}
}

func TestBookingEmailShowModes(t *testing.T) {
	terminal := output.Options{IsTerminal: true}
	for _, tc := range []struct {
		name, cmd string
		opts      output.Options
		omit      bool
	}{
		{"tty", "booking-emails", terminal, true},
		{"json", "booking-emails", output.Options{IsTerminal: true, JSON: true}, false},
		{"quiet", "booking-emails", output.Options{IsTerminal: true, Quiet: true}, false},
		{"pipe", "booking-emails", output.Options{}, false},
		{"document", "documents", terminal, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
				resource := "emails"
				if tc.cmd == "documents" {
					resource = "documents"
				}
				if r.Method != "GET" || r.URL.RequestURI() != "/v2/trip/42/activity/8/"+resource+"/55" || r.Header.Get("Authorization") != "Token test-token" {
					t.Errorf("unexpected %s %s", r.Method, r.URL)
				}
				io.WriteString(w, `{"id":55,"content":"Booking confirmed","attachments":[{"filename":"file.pdf","payload":"private"}]}`)
			})
			a.args = []string{tc.cmd, "show", "55", "--trip", "42", "--parent", "activity:8"}
			a.out = tc.opts
			if err := a.execute(t.Context()); err != nil {
				t.Fatal(err)
			}
			got := a.stdout.(*bytes.Buffer).Bytes()
			if !json.Valid(got) || !bytes.Contains(got, []byte("Booking confirmed")) || !bytes.Contains(got, []byte("file.pdf")) || bytes.Contains(got, []byte("private")) == tc.omit || bytes.Contains(got, []byte("--json")) != tc.omit {
				t.Fatalf("unexpected show result %q", got)
			}
		})
	}
}

func BenchmarkBookingEmailShowTerminal(b *testing.B) {
	email := map[string]any{
		"content":     "Booking confirmed",
		"attachments": []any{map[string]any{"filename": "flight.pdf", "payload": strings.Repeat("A", 4*(((1<<20)+2)/3))}},
	}
	for _, mode := range []string{"full", "omitted"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var err error
				if mode == "full" {
					err = output.Render(io.Discard, output.Options{IsTerminal: true}, output.Result{Data: email})
				} else {
					err = writeBookingEmail(io.Discard, email)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
