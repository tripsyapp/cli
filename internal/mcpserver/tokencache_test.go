package mcpserver

import (
	"context"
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
