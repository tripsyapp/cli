package cli

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tripsyapp/cli/v2/internal/output"
)

func TestCategoryListDetails(t *testing.T) {
	const rows = `{"results":[{"id":4,"owner":7,"slug":"food","name":"Food","icon_name":"fork","color":"ABCDEF"},{"id":8,"owner":9,"name":"Rides"}]}`
	const first = "Category\n  id: 4\n  owner: 7\n  name: Food\n  slug: food\n  icon_name: fork\n  color: ABCDEF\n"
	const second = "Category\n  id: 8\n  owner: 9\n  name: Rides\n"
	for _, tt := range []struct{ args, query, body, want string }{
		{"list --details", "", rows, first + second},
		{"ls --details --updated-since 2026-01-01", "updatedSince=2026-01-01", rows, first + second},
		{"list --details --fields owner,name", "fields=owner%2Cname", rows, "Category\n  owner: 7\n  name: Food\nCategory\n  owner: 9\n  name: Rides\n"},
		{"list --details --fields-exclude owner", "fields%21=owner", rows, strings.ReplaceAll(strings.ReplaceAll(first+second, "  owner: 7\n", ""), "  owner: 9\n", "")},
		{"list --details --without-fields name,owner,slug,icon_name,color", "fields%21=name%2Cowner%2Cslug%2Cicon_name%2Ccolor", rows, "Category\n  id: 4\nCategory\n  id: 8\n"},
		{"list --details", "", `{"results":[]}`, "No categories.\n"},
		{"list --details --deleted", "deleted=true", `{"results":[{"id":8}]}`, "Categories\n  8\n"},
		{"list", "", rows, "Categories\n  4  food  Food  fork  ABCDEF\n  8  Rides\n"},
		{"list --details", "", `{"results":[{"owner":{"secret":1},"name":"A\nB\r\u001b[2J\u009b\u202e","slug":"café","extra\u001b":"secret"}]}`, "Category\n  name: A\\nB\\r\\x1b[2J\\u009b\\u202e\n  slug: café\n"},
	} {
		t.Run(tt.args, func(t *testing.T) {
			a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/v1/categories" || r.URL.RawQuery != tt.query {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				io.WriteString(w, tt.body)
			})
			a.out = output.Options{IsTerminal: true}
			if err := a.categories(t.Context(), strings.Fields(tt.args)); err != nil {
				t.Fatal(err)
			}
			if got := a.stdout.(*bytes.Buffer).String(); got != tt.want {
				t.Errorf("got %q want %q", got, tt.want)
			}
		})
	}
}

func TestCategoryDetailsPreserveMachineOutput(t *testing.T) {
	a, cleanup := testAPIApp(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"results":[{"id":7,"owner":3,"name":"Food\nTours","extra":"kept"}]}`)
	})
	defer cleanup()
	buf := a.stdout.(*bytes.Buffer)
	for _, opts := range []output.Options{{}, {IsTerminal: true, JSON: true}, {IsTerminal: true, Quiet: true}} {
		a.out = opts
		buf.Reset()
		if err := a.categories(t.Context(), []string{"list"}); err != nil {
			t.Fatal(err)
		}
		want := buf.String()
		buf.Reset()
		if err := a.categories(t.Context(), []string{"list", "--details"}); err != nil {
			t.Fatal(err)
		}
		if got := buf.String(); got != want || !strings.Contains(got, "kept") {
			t.Errorf("options %+v got %q want %q", opts, got, want)
		}
	}
}

func TestCategoryDetailsNoPartialOutput(t *testing.T) {
	a := singleRequestApp(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		io.WriteString(w, `{"results":[{"id":7,"owner":3,"name":"Food"}`)
	})
	a.out = output.Options{IsTerminal: true}
	if err := a.categories(t.Context(), []string{"list", "--details"}); err == nil || a.stdout.(*bytes.Buffer).Len() != 0 {
		t.Fatalf("expected a failed list without partial output, got %v and %q", err, a.stdout)
	}
}
