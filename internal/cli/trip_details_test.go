package cli

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/output"
)

func TestTripListDetails(t *testing.T) {
	for _, tt := range []struct{ args, want string }{
		{"list --details", "Trip\n  id: 1\n  name: Rome\n  timezone: Europe/Rome\n  description: Pasta\n  starts_at: 2026-06-01T14:00:00+02:00\n  owner: 7\n  collaborators: 3\nTrip\n  id: 3\n  name: Later\n  has_dates: false\n  owner: 7\n"},
		{"ls --details --fields name,starts_at", "Trip\n  name: Rome\n  starts_at: 2026-06-01T14:00:00+02:00\nTrip\n  name: Later\n"},
		{"following --details --fields name,description", "Trip\n  name: London\n  description: Tea\n"},
		{"friends --details --fields-exclude guests,owner", "Trip\n  id: 2\n  name: London\n  description: Tea\n"},
		{"following --details --without-fields guests", "Trip\n  id: 2\n  name: London\n  description: Tea\n  owner: 8\n"},
		{"list", "Trips\n  1  Rome  2026-06-01T14:00:00+02:00  Europe/Rome\n  3  Later\n"},
	} {
		t.Run(tt.args, func(t *testing.T) {
			var requests atomic.Int32
			a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				switch r.URL.Path {
				case "/v1/me":
					io.WriteString(w, `{"id":7}`)
				case "/v2/trips/":
					if r.URL.Query().Get("page") == "2" {
						io.WriteString(w, `{"results":[{"id":2,"name":"London","owner":8,"guests":[{"id":7,"name":"Private","permissions":{"is_travelling":false}}],"description":"Tea"},{"id":3,"name":"Later","owner":7,"has_dates":false,"starts_at":"2027-01-01","ends_at":"2027-02-01"}]}`)
						return
					}
					q := r.URL.Query()
					if q.Get("updatedSince") != "2026-06-01" || (strings.Contains(tt.args, "--fields ") && !strings.Contains(q.Get("fields"), "guests")) {
						t.Errorf("unexpected query %s", r.URL)
					}
					io.WriteString(w, `{"results":[{"id":1,"name":"Rome","owner":7,"collaborators":3,"timezone":"Europe/Rome","starts_at":"2026-06-01T12:00:00Z","description":"Pasta"}],"next":"/v2/trips/?page=2"}`)
				default:
					t.Errorf("unexpected request %s", r.URL)
				}
			})
			defer cleanup()
			a.out = output.Options{IsTerminal: true}
			if err := a.trips(t.Context(), append(strings.Fields(tt.args), "--updated-since", "2026-06-01")); err != nil {
				t.Fatal(err)
			}
			if got := a.stdout.(*bytes.Buffer).String(); got != tt.want || requests.Load() != 3 {
				t.Errorf("got %d requests and %q, want 3 requests and %q", requests.Load(), got, tt.want)
			}
		})
	}
}

func TestTripDetailsSafeTerminal(t *testing.T) {
	fs, err := parseFlags([]string{"--details"}, "details")
	if err != nil {
		t.Fatal(err)
	}
	if got := formatTripList("Following trips", nil, fs); got != "No following trips.\n" {
		t.Fatal(got)
	}
	data := []any{map[string]any{"name": "Rome\x1b[2J", "description": "Trip\r\nFake\a\u202etest", "other\x1b": "Hi", "guests": []any{map[string]any{"name": "A\u009bB"}}}}
	result := formatTripList("Trips", data, fs)
	if strings.ContainsAny(result, "\x1b\r\a\u202e\u009b") || !strings.Contains(result, `description: Trip\r\nFake\a\u202etest`) || !strings.Contains(result, `Rome\x1b[2J`) || !strings.Contains(result, "guests:") {
		t.Fatalf("unsafe or missing fields %q", result)
	}
}

func TestTripDetailsPreserveOtherOutputs(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/me" {
			io.WriteString(w, `{"id":7}`)
			return
		}
		if r.URL.Query().Get("deleted") == "true" {
			if r.URL.Query().Get("fields") != "id" {
				t.Errorf("unexpected query %s", r.URL)
			}
			io.WriteString(w, `{"results":[{"id":3}]}`)
			return
		}
		io.WriteString(w, `{"results":[{"id":1,"owner":7,"name":"Rome","description":"Hi\nBye"}]}`)
	})
	defer cleanup()
	buf := a.stdout.(*bytes.Buffer)
	for _, opts := range []output.Options{{}, {IsTerminal: true, JSON: true}, {IsTerminal: true, Quiet: true}, {IsTerminal: true}} {
		a.out = opts
		args := []string{"list"}
		if opts.IsTerminal && !opts.JSON && !opts.Quiet {
			args = append(args, "--deleted")
		}
		buf.Reset()
		if err := a.trips(t.Context(), args); err != nil {
			t.Fatal(err)
		}
		want := buf.String()
		buf.Reset()
		if err := a.trips(t.Context(), append(args, "--details")); err != nil {
			t.Fatal(err)
		}
		if got := buf.String(); got != want {
			t.Errorf("options %+v got %q want %q", opts, got, want)
		}
	}
}

func TestTripDetailsFailedPage(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			w.Header().Set("Content-Length", "100")
			io.WriteString(w, "{")
			return
		}
		io.WriteString(w, `{"results":[{"id":1,"owner":7,"name":"Rome"}],"next":"/v2/trips/?page=2"}`)
	})
	defer cleanup()
	a.out = output.Options{IsTerminal: true}
	if err := a.trips(t.Context(), []string{"list", "--details"}); err == nil || a.stdout.(*bytes.Buffer).Len() != 0 {
		t.Fatalf("expected page failure without output, got %v and %q", err, a.stdout)
	}
}
