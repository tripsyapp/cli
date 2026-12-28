package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
)

const maxCachedIdentities = 1024

type tokenCacheEntry struct {
	timer      *time.Timer
	info       *auth.TokenInfo
	expiration time.Time
}

// A lookup publishes its result only to callers already waiting on done.
// Closing done synchronizes access to entry and err.
type tokenLookup struct {
	done  chan struct{}
	entry tokenCacheEntry
	err   error
}

type tokenCache struct {
	ttl     time.Duration
	mu      sync.Mutex
	m       map[string]tokenCacheEntry
	pending map[string]*tokenLookup
}

func newTokenCache(ttl time.Duration) *tokenCache {
	return &tokenCache{ttl: ttl, m: make(map[string]tokenCacheEntry), pending: make(map[string]*tokenLookup)}
}

func (c *tokenCache) key(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (c *tokenCache) get(token string) (*auth.TokenInfo, bool) {
	key := c.key(token)
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.m[key]
	if !ok {
		return nil, false
	}
	info, valid := entry.forToken(token)
	if !valid {
		entry.timer.Stop()
		delete(c.m, key)
	}
	return info, valid
}

func (entry tokenCacheEntry) forToken(token string) (*auth.TokenInfo, bool) {
	if entry.info == nil || !time.Now().Before(entry.expiration) {
		return nil, false
	}
	info := cloneTokenInfo(entry.info)
	if info.Extra == nil {
		info.Extra = make(map[string]any)
	}
	info.Extra[tokenInfoTripsyTokenKey] = token
	return info, true
}

// Return a sanitized entry for concurrent callers even when the cache is full.
func (c *tokenCache) put(token string, info *auth.TokenInfo) tokenCacheEntry {
	if info == nil {
		return tokenCacheEntry{}
	}
	expiration := time.Now().Add(c.ttl)
	if !info.Expiration.IsZero() && info.Expiration.Before(expiration) {
		expiration = info.Expiration
	}
	key := c.key(token)
	cached := cloneTokenInfo(info)
	delete(cached.Extra, tokenInfoTripsyTokenKey)
	entry := tokenCacheEntry{info: cached, expiration: expiration}
	c.mu.Lock()
	defer c.mu.Unlock()
	if previous, ok := c.m[key]; ok {
		previous.timer.Stop()
	} else if len(c.m) >= maxCachedIdentities {
		return entry
	}
	entry.timer = time.AfterFunc(time.Until(expiration), func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.m[key].info == cached {
			delete(c.m, key)
		}
	})
	c.m[key] = entry
	return entry
}

func cloneTokenInfo(info *auth.TokenInfo) *auth.TokenInfo {
	if info == nil {
		return nil
	}
	clone := *info
	if info.Scopes != nil {
		clone.Scopes = append([]string(nil), info.Scopes...)
	}
	if info.Extra != nil {
		clone.Extra = make(map[string]any, len(info.Extra))
		for key, value := range info.Extra {
			clone.Extra[key] = value
		}
	}
	return &clone
}

func cachedVerifier(verifier auth.TokenVerifier, ttl time.Duration) auth.TokenVerifier {
	cache := newTokenCache(ttl)
	return func(ctx context.Context, token string, r *http.Request) (*auth.TokenInfo, error) {
		trimmed := strings.TrimSpace(token)
		if trimmed == "" {
			return verifier(ctx, token, r)
		}
		var lookup *tokenLookup
		for {
			if info, ok := cache.get(trimmed); ok {
				return info, nil
			}
			key := cache.key(trimmed)
			cache.mu.Lock()
			lookup = cache.pending[key]
			if lookup == nil {
				lookup = &tokenLookup{done: make(chan struct{})}
				cache.pending[key] = lookup
				cache.mu.Unlock()
				defer func() {
					cache.mu.Lock()
					delete(cache.pending, key)
					close(lookup.done)
					cache.mu.Unlock()
				}()
				break
			}
			cache.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-lookup.done:
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if lookup.err != nil {
				return nil, lookup.err
			}
			if info, ok := lookup.entry.forToken(trimmed); ok {
				return info, nil
			}
			// Retry if the first caller canceled or the identity expired.
		}
		// A previous lookup may have completed before the pending check.
		if info, ok := cache.get(trimmed); ok {
			return info, nil
		}
		info, err := verifier(ctx, token, r)
		if err != nil {
			if ctx.Err() == nil {
				lookup.err = err
			}
			return nil, err
		}
		lookup.entry = cache.put(trimmed, info)
		return info, nil
	}
}
