package mcpserver

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
)

func TestVerifierCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		verify := shareInFlightVerification(func(ctx context.Context, _ string, _ *http.Request) (*auth.TokenInfo, error) {
			if calls.Add(1) == 1 {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &auth.TokenInfo{UserID: "42"}, nil
		})
		leader, cancelLeader := context.WithCancel(t.Context())
		defer cancelLeader()
		waiter, cancelWaiter := context.WithCancel(t.Context())
		defer cancelWaiter()
		run := func(ctx context.Context) <-chan error {
			done := make(chan error, 1)
			go func() {
				_, err := verify(ctx, "example", nil)
				done <- err
			}()
			return done
		}
		first := run(leader)
		synctest.Wait()
		second, third := run(waiter), run(t.Context())
		synctest.Wait()
		cancelWaiter()
		if err := <-second; err != context.Canceled {
			t.Errorf("waiting caller got %v", err)
		}
		cancelLeader()
		if err := <-first; err != context.Canceled {
			t.Errorf("first caller got %v", err)
		}
		if err := <-third; err != nil || calls.Load() != 2 {
			t.Errorf("expected independent retry, got %d calls and error %v", calls.Load(), err)
		}
	})
}

// All callers arrive during the first lookup for their token. Mutation of one
// result must not affect the other callers, even for the same credential.
func TestConcurrentVerifierLookups(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		var revoked atomic.Bool
		verify := shareInFlightVerification(func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
			calls.Add(1)
			time.Sleep(time.Second)
			switch token {
			case "alice":
				if revoked.Load() {
					return nil, auth.ErrInvalidToken
				}
			case "rejected":
				return nil, auth.ErrInvalidToken
			case "dropped":
				return nil, io.ErrUnexpectedEOF
			}
			return &auth.TokenInfo{
				UserID:     token,
				Expiration: time.Now().Add(time.Minute),
				Scopes:     []string{"profile"},
				Extra:      map[string]any{tokenInfoTripsyTokenKey: token, tokenInfoAuthSchemeKey: "Bearer"},
			}, nil
		})
		cases := map[string]error{"alice": nil, "bob": nil, "rejected": auth.ErrInvalidToken, "dropped": io.ErrUnexpectedEOF}
		for round := 1; round <= 2; round++ {
			if round == 2 {
				revoked.Store(true)
				cases["alice"] = auth.ErrInvalidToken
			}
			var group sync.WaitGroup
			for token, wantErr := range cases {
				for range 24 {
					group.Go(func() {
						info, err := verify(t.Context(), token, nil)
						if err != wantErr {
							t.Errorf("%s: error = %v, want %v", token, err, wantErr)
						}
						if wantErr != nil {
							if info != nil {
								t.Error("unexpected identity on failure")
							}
							return
						}
						if info == nil || info.UserID != token || info.Extra[tokenInfoTripsyTokenKey] != token || info.Extra[tokenInfoAuthSchemeKey] != "Bearer" || info.Scopes[0] != "profile" {
							t.Error("expected independent request identity")
							return
						}
						info.Scopes[0] = "mutated"
						info.Extra[tokenInfoTripsyTokenKey] = "mutated"
					})
				}
			}
			group.Wait()
			if got, want := int(calls.Load()), round*len(cases); got != want {
				t.Errorf("after round %d: lookups = %d, want %d", round, got, want)
			}
		}
	})
}

func TestVerifierWaiterRechecksExpiredIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		verify := shareInFlightVerification(func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
			if calls.Add(1) == 1 {
				expiry := time.Now().Add(time.Second)
				time.Sleep(time.Second)
				return &auth.TokenInfo{UserID: "expired", Expiration: expiry}, nil
			}
			return nil, auth.ErrInvalidToken
		})
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = verify(t.Context(), "example", nil)
		}()
		synctest.Wait()
		info, err := verify(t.Context(), "example", nil)
		<-done
		if info != nil || err != auth.ErrInvalidToken || calls.Load() != 2 {
			t.Fatalf("expected fresh rejection, got %v, %v, calls=%d", info, err, calls.Load())
		}
	})
}

func TestVerifierRequiresOneCompleteIdentity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		wantID string
	}{
		{"two objects", `{"id":"42","sub":"42"} {"id":"43","sub":"43"}`, ""},
		{"truncated suffix", `{"id":"42","sub":"42"} {`, ""},
		{"wrong case", `{"ID":"42","SUB":"42"}`, ""},
		{"nested identity", `{"id":{"id":42},"sub":["42"]}`, ""},
		{"integer with whitespace", "  {\"id\":9007199254740993,\"sub\":9007199254740993} \n", "9007199254740993"},
		{"unrelated claims", `{"id":"42","sub":"42","other":[{"sub":"43"}]}`, "42"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.WriteString(w, tc.body)
			}))
			defer upstream.Close()
			for _, verify := range []auth.TokenVerifier{HostedTokenVerifier(upstream.URL, upstream.URL+"/userinfo"), BearerTokenVerifier(upstream.URL)} {
				info, err := verify(t.Context(), "example", nil)
				if tc.wantID == "" {
					if err == nil || info != nil {
						t.Error("accepted invalid identity")
					}
				} else if err != nil || info == nil || info.UserID != tc.wantID {
					t.Error("valid identity changed or rejected")
				}
			}
			if got := calls.Load(); got != 2 {
				t.Errorf("got %d upstream calls, want 2 without fallback", got)
			}
		})
	}
}

func TestVerifierInterruptedPartialContent(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusPartialContent)
		io.WriteString(w, `{"sub":"private","id":"private"}`)
	}))
	defer upstream.Close()
	for _, verify := range []auth.TokenVerifier{HostedTokenVerifier(upstream.URL, upstream.URL+"/userinfo"), BearerTokenVerifier(upstream.URL)} {
		info, err := verify(t.Context(), "example", nil)
		if info != nil || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("expected a read failure, got %v", err)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("unexpected fallback on interrupted verification")
	}
}
