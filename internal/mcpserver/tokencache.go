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

type tokenCache struct {
	ttl     time.Duration
	mu      sync.Mutex
	m       map[string]tokenCacheEntry
	pending map[string]chan struct{}
}

func newTokenCache(ttl time.Duration) *tokenCache {
	return &tokenCache{ttl: ttl, m: make(map[string]tokenCacheEntry), pending: make(map[string]chan struct{})}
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
	if !time.Now().Before(entry.expiration) {
		entry.timer.Stop()
		delete(c.m, key)
		return nil, false
	}
	info := cloneTokenInfo(entry.info)
	if info.Extra == nil {
		info.Extra = make(map[string]any)
	}
	info.Extra[tokenInfoTripsyTokenKey] = token
	return info, true
}

func (c *tokenCache) put(token string, info *auth.TokenInfo) {
	if info == nil {
		return
	}
	expiration := time.Now().Add(c.ttl)
	if !info.Expiration.IsZero() && info.Expiration.Before(expiration) {
		expiration = info.Expiration
	}
	key := c.key(token)
	cached := cloneTokenInfo(info)
	delete(cached.Extra, tokenInfoTripsyTokenKey)
	c.mu.Lock()
	defer c.mu.Unlock()
	if previous, ok := c.m[key]; ok {
		previous.timer.Stop()
	} else if len(c.m) >= maxCachedIdentities {
		return
	}
	timer := time.AfterFunc(time.Until(expiration), func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.m[key].info == cached {
			delete(c.m, key)
		}
	})
	c.m[key] = tokenCacheEntry{info: cached, expiration: expiration, timer: timer}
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
		for {
			if info, ok := cache.get(trimmed); ok {
				return info, nil
			}
			key := cache.key(trimmed)
			cache.mu.Lock()
			wait := cache.pending[key]
			if wait == nil {
				wait = make(chan struct{})
				cache.pending[key] = wait
				cache.mu.Unlock()
				defer func() {
					cache.mu.Lock()
					delete(cache.pending, key)
					close(wait)
					cache.mu.Unlock()
				}()
				break
			}
			cache.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-wait:
			}
		}
		// A previous lookup may have completed before the pending check.
		if info, ok := cache.get(trimmed); ok {
			return info, nil
		}
		info, err := verifier(ctx, token, r)
		if err != nil {
			return nil, err
		}
		cache.put(trimmed, info)
		return info, nil
	}
}
