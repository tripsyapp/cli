package mcpserver

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
)

func TestTokenCacheReturnsCopies(t *testing.T) {
	cache := newTokenCache(time.Minute)
	cache.put("token", &auth.TokenInfo{
		Scopes: []string{"profile"},
		UserID: "user-1",
		Extra:  map[string]any{tokenInfoTripsyTokenKey: "token"},
	})

	first, ok := cache.get("token")
	if !ok {
		t.Fatal("expected cached token")
	}
	first.Scopes[0] = "mutated"
	first.Extra[tokenInfoTripsyTokenKey] = "mutated"

	second, ok := cache.get("token")
	if !ok {
		t.Fatal("expected cached token")
	}
	if second.Scopes[0] != "profile" {
		t.Fatalf("Scopes[0] = %q, want profile", second.Scopes[0])
	}
	if second.Extra[tokenInfoTripsyTokenKey] != "token" {
		t.Fatalf("cached token extra = %v, want token", second.Extra[tokenInfoTripsyTokenKey])
	}
}

func TestIdentityCacheLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newTokenCache(time.Minute)
		const token = "example"
		c.put(token, &auth.TokenInfo{UserID: "42", Extra: map[string]any{tokenInfoTripsyTokenKey: token}, Expiration: time.Now().Add(time.Second)})
		c.mu.Lock()
		if _, ok := c.m[c.key(token)].info.Extra[tokenInfoTripsyTokenKey]; ok {
			t.Error("expected identity metadata only")
		}
		c.mu.Unlock()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		c.mu.Lock()
		if len(c.m) != 0 {
			t.Error("expected empty cache")
		}
		c.mu.Unlock()
		for i := range maxCachedIdentities + 1 {
			c.put(strconv.Itoa(i), &auth.TokenInfo{})
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if len(c.m) != maxCachedIdentities {
			t.Error("unexpected cache size")
		}
	})
}

func TestConcurrentVerifierLookups(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		verify := cachedVerifier(func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
			calls.Add(1)
			time.Sleep(time.Second)
			return &auth.TokenInfo{UserID: "42", Extra: map[string]any{tokenInfoTripsyTokenKey: "example"}}, nil
		}, time.Minute)
		var group sync.WaitGroup
		for range 10 {
			group.Go(func() {
				info, err := verify(t.Context(), "example", nil)
				if err != nil || info.UserID != "42" || info.Extra[tokenInfoTripsyTokenKey] != "example" {
					t.Error("expected request identity")
				}
			})
		}
		group.Wait()
		if calls.Load() != 1 {
			t.Errorf("calls = %d", calls.Load())
		}
	})
}

func TestUncachedVerifierBurst(t *testing.T) {
	for _, mode := range []string{"rejected", "unavailable", "full"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls atomic.Int32
				var wantErr error
				switch mode {
				case "rejected":
					wantErr = auth.ErrInvalidToken
				case "unavailable":
					wantErr = io.ErrUnexpectedEOF
				}
				verify := cachedVerifier(func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
					if token == "example" {
						calls.Add(1)
						time.Sleep(time.Second)
						if wantErr != nil {
							return nil, wantErr
						}
					}
					return &auth.TokenInfo{UserID: token, Scopes: []string{"profile"}, Extra: map[string]any{tokenInfoTripsyTokenKey: token}}, nil
				}, time.Minute)
				if mode == "full" {
					for i := range maxCachedIdentities {
						if _, err := verify(t.Context(), strconv.Itoa(i), nil); err != nil {
							t.Fatal(err)
						}
					}
				}

				var group sync.WaitGroup
				for range 24 {
					group.Go(func() {
						info, err := verify(t.Context(), "example", nil)
						if err != wantErr {
							t.Errorf("error = %v, want %v", err, wantErr)
						}
						if wantErr != nil {
							if info != nil {
								t.Error("unexpected identity on failure")
							}
							return
						}
						if info == nil || info.UserID != "example" || info.Extra[tokenInfoTripsyTokenKey] != "example" || info.Scopes[0] != "profile" {
							t.Error("expected independent request identity")
							return
						}
						info.Scopes[0] = "mutated"
						info.Extra[tokenInfoTripsyTokenKey] = "mutated"
					})
				}
				group.Wait()
				if got := calls.Load(); got != 1 {
					t.Errorf("concurrent lookups = %d, want 1", got)
				}
				// Neither an error nor a success beyond capacity persists.
				if _, err := verify(t.Context(), "example", nil); err != wantErr || calls.Load() != 2 {
					t.Errorf("expected fresh lookup, got %d calls and error %v", calls.Load(), err)
				}
			})
		})
	}
}

func TestVerifierCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		verify := cachedVerifier(func(ctx context.Context, _ string, _ *http.Request) (*auth.TokenInfo, error) {
			if calls.Add(1) == 1 {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &auth.TokenInfo{UserID: "42"}, nil
		}, time.Minute)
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
