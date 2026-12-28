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
		{"details", activityResource, terminal, "list --details", "", ""},
		{"details hostings", hostingResource, terminal, "ls --details", "", ""},
		{"details selected", activityResource, terminal, "list --details --fields name,id", "name,id", ""},
		{"details excluded", activityResource, terminal, "list --details --without-fields notes", "", "notes"},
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
			a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if q.Get("fields") != tt.fields || q.Get("fields!") != tt.exclude {
					t.Errorf("unexpected fields in %s, want fields=%q fields!=%q", r.URL, tt.fields, tt.exclude)
				}
				io.WriteString(w, `{"results":[]}`)
			})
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

func TestTerminalListDetails(t *testing.T) {
	const first = `{"id":1,"name":"Outbound","departure_at":"2026-06-03T01:00:00Z","departure_timezone":"America/New_York","arrival_at":"2026-06-03T09:00:00Z","arrival_timezone":"Europe/Rome","provider_reservation_code":"XYZ123"}`
	const second = `{"id":2,"name":"Return","notes":"Desk 3","assigned_users":[7]}`
	var calls atomic.Int32
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v2/trip/42/transportations/" || r.URL.Query().Get("transportationType") != "airplane" || r.URL.Query().Has("fields") {
			t.Errorf("unexpected request %s", r.URL)
		}
		if r.URL.Query().Get("page") == "2" {
			fmt.Fprintf(w, `{"results":[%s]}`, second)
			return
		}
		fmt.Fprintf(w, `{"next":"/v2/trip/42/transportations/?transportationType=airplane&page=2","results":[%s]}`, first)
	})
	defer cleanup()
	a.out = output.Options{IsTerminal: true}
	if err := a.resource(t.Context(), transportationResource, []string{"list", "--details", "--trip", "42", "--transportation-type", "airplane"}); err != nil {
		t.Fatal(err)
	}
	var want string
	for _, raw := range []string{first, second} {
		var item map[string]any
		if err := decodePayload(raw, &item); err != nil {
			t.Fatal(err)
		}
		want += formatFullObject("Transportation", item, transportationResource.DetailFields...)
	}
	if got := a.stdout.(*bytes.Buffer).String(); got != want || !strings.Contains(got, "2026-06-02T21:00:00-04:00") || !strings.Contains(got, "2026-06-03T11:00:00+02:00") || calls.Load() != 2 {
		t.Errorf("got %d requests and output %q, want 2 requests and %q", calls.Load(), got, want)
	}
}

func TestExpenseListDetails(t *testing.T) {
	a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/v1/trip/42/expenses" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		io.WriteString(w, `{"results":[{"id":1,"title":"Lunch","owner":7,"type":"meal"},{"id":2,"title":"Taxi","owner":8,"type":null}]}`)
	})
	a.out = output.Options{IsTerminal: true}
	if err := a.resource(t.Context(), expenseResource, []string{"list", "--details", "--trip", "42"}); err != nil {
		t.Fatal(err)
	}
	want := "Expense\n  id: 1\n  title: Lunch\n  owner: 7\n  type: meal\n" +
		"Expense\n  id: 2\n  title: Taxi\n  owner: 8\n  type: null\n"
	if got := a.stdout.(*bytes.Buffer).String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestListDetailsNoPartialOutput(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			w.Header().Set("Content-Length", "100")
			io.WriteString(w, `{"results":[`)
			return
		}
		io.WriteString(w, `{"next":"/v2/trip/42/activities/?page=2","results":[{"id":1,"notes":"Arrive early"}]}`)
	})
	defer cleanup()
	a.out = output.Options{IsTerminal: true}
	if err := a.resource(t.Context(), activityResource, []string{"list", "--trip", "42", "--details"}); err == nil || a.stdout.(*bytes.Buffer).Len() != 0 {
		t.Fatalf("expected a failed list with no output, got %v, %q", err, a.stdout)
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

// Compare reviewing all twelve stops in show format over a 50 ms link.
func BenchmarkTerminalItineraryReview(b *testing.B) {
	benchmarkTerminalReview(b, activityResource, func(i int) string {
		return fmt.Sprintf(`{"id":%d,"name":"Stop %d","starts_at":"2026-06-03T09:00:00Z","timezone":"Europe/Rome","notes":"Arrive early","provider_reservation_code":"RES%d"}`, i, i, i)
	})
}

func BenchmarkTerminalExpenseReview(b *testing.B) {
	benchmarkTerminalReview(b, expenseResource, func(i int) string {
		return fmt.Sprintf(`{"id":%d,"title":"Dinner","price":42.5,"currency":"EUR","date":"2026-06-03","owner":%d,"type":"meal"}`, i, 7+i%2)
	})
}

func benchmarkTerminalReview(b *testing.B, spec resourceSpec, item func(int) string) {
	rows := make(map[string]string)
	var items []string
	for i := 1; i <= 12; i++ {
		row := item(i)
		items = append(items, row)
		rows[spec.formatReadDetailPath("42", fmt.Sprint(i))] = row
	}
	rows[spec.formatReadListPath("42")] = `{"results":[` + strings.Join(items, ",") + `]}`
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := rows[r.URL.RequestURI()]
		if !ok {
			http.Error(w, "unexpected URL", http.StatusBadRequest)
			return
		}
		calls.Add(1)
		time.Sleep(50 * time.Millisecond)
		io.WriteString(w, body)
	}))
	defer srv.Close()
	a := app{client: api.NewClient(srv.URL, "test-token"), stdout: io.Discard, out: output.Options{IsTerminal: true}}
	for _, mode := range []string{"show", "list"} {
		b.Run(mode, func(b *testing.B) {
			calls.Store(0)
			var commands [][]string
			if mode == "show" {
				for i := range items {
					commands = append(commands, []string{"show", "--trip", "42", fmt.Sprint(i + 1)})
				}
			} else {
				commands = [][]string{{"list", "--trip", "42", "--details"}}
			}
			for b.Loop() {
				for _, args := range commands {
					if err := a.resource(b.Context(), spec, args); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportMetric(float64(calls.Load())/float64(b.N), "requests/op")
		})
	}
}
