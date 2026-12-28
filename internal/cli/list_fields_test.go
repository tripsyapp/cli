package cli

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/output"
)

func TestTerminalListFields(t *testing.T) {
	terminal := output.Options{IsTerminal: true}
	for _, tt := range []struct {
		name            string
		spec            resourceSpec
		out             output.Options
		args            string
		fields, exclude string
	}{
		{"activities", activityResource, terminal, "list", "activity_type,ends_at,id,name,starts_at,timezone", ""},
		{"hostings", hostingResource, terminal, "ls", "address,ends_at,id,name,starts_at,timezone", ""},
		{"transportations", transportationResource, terminal, "list", "arrival_at,arrival_timezone,departure_at,departure_timezone,id,name,transportation_type", ""},
		{"expenses", expenseResource, terminal, "list", "", ""},
		{"detail", activityResource, terminal, "show 1", "", ""},
		{"deleted", activityResource, terminal, "list --deleted", "", ""},
		{"empty", activityResource, terminal, "list --fields=", "", ""},
		{"selected", activityResource, terminal, "list --fields name,id", "name,id", ""},
		{"excluded", activityResource, terminal, "list --fields-exclude address", "", "address"},
		{"alias", activityResource, terminal, "list --without-fields name", "", "name"},
		{"pipe", activityResource, output.Options{}, "list", "", ""},
		{"json", activityResource, output.Options{IsTerminal: true, JSON: true}, "list", "", ""},
		{"quiet", activityResource, output.Options{IsTerminal: true, Quiet: true}, "list", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if q.Get("fields") != tt.fields || q.Get("fields!") != tt.exclude {
					t.Errorf("unexpected fields in %s, want fields=%q fields!=%q", r.URL, tt.fields, tt.exclude)
				}
				io.WriteString(w, `{"results":[]}`)
			})
			defer cleanup()
			a.out = tt.out
			if err := a.resource(t.Context(), tt.spec, append(strings.Fields(tt.args), "--trip", "42")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTerminalListPreservesFiltersAndLocalTimes(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("transportationType") != "airplane" || q.Get("updatedSince") != "2026-06-01T00:00:00Z" || q.Get("fields") == "" {
			t.Errorf("missing filter or projection in %s", r.URL)
		}
		if q.Get("page") == "2" {
			io.WriteString(w, `{"results":[{"id":2,"name":"Return"}]}`)
			return
		}
		q.Set("page", "2")
		fmt.Fprintf(w, `{"next":%q,"results":[{"id":1,"name":"Outbound","departure_at":"2026-06-03T01:00:00Z","departure_timezone":"America/New_York","arrival_at":"2026-06-03T09:00:00Z","arrival_timezone":"Europe/Rome"}]}`, r.URL.Path+"?"+q.Encode())
	})
	defer cleanup()
	a.out = output.Options{IsTerminal: true}
	if err := a.resource(t.Context(), transportationResource, []string{"list", "--trip", "42", "--transportation-type", "airplane", "--updated-since", "2026-06-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if got := a.stdout.(*bytes.Buffer).String(); !strings.Contains(got, "1  Outbound  2026-06-02T21:00:00-04:00  2026-06-03T11:00:00+02:00\n  2  Return\n") {
		t.Errorf("unexpected output %q", got)
	}
}

// Model one page over a 2 Mbit/s connection with 25 ms of latency.
func BenchmarkTerminalActivityList(b *testing.B) {
	for _, size := range []int{64, 4096} {
		b.Run(fmt.Sprintf("notes_%d", size), func(b *testing.B) {
			var full, selected []string
			for i := 1; i <= 50; i++ {
				row := fmt.Sprintf(`{"id":%d,"name":"Booking","activity_type":"tour","starts_at":"2026-04-01T10:00:00Z","ends_at":"2026-04-01T11:00:00Z","timezone":"Europe/Rome"`, i)
				selected = append(selected, row+"}")
				full = append(full, row+`,"address":"Rome","notes":"`+strings.Repeat("a", size)+`"}`)
			}
			bodies := map[string][]byte{
				"": []byte(`{"results":[` + strings.Join(full, ",") + `]}`),
				"activity_type,ends_at,id,name,starts_at,timezone": []byte(`{"results":[` + strings.Join(selected, ",") + `]}`),
			}
			var transferred atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, ok := bodies[r.URL.Query().Get("fields")]
				if !ok {
					http.Error(w, "unexpected fields", 400)
					return
				}
				transferred.Add(int64(len(body)))
				time.Sleep(25*time.Millisecond + time.Duration(len(body))*time.Second/250000)
				w.Write(body)
			}))
			defer srv.Close()
			a := app{client: api.NewClient(srv.URL, "test-token"), stdout: io.Discard, out: output.Options{IsTerminal: true}}
			for b.Loop() {
				if err := a.resource(b.Context(), activityResource, []string{"list", "--trip", "42"}); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(transferred.Load())/float64(b.N), "response-B/op")
		})
	}
}
