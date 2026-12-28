package mcpserver

import (
	"context"
	"crypto/sha256"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
)

type tokenLookup struct {
	done chan struct{}
	info *auth.TokenInfo
	err  error
}

func cloneTokenInfo(info *auth.TokenInfo) *auth.TokenInfo {
	clone := *info
	clone.Scopes = slices.Clone(info.Scopes)
	clone.Extra = maps.Clone(info.Extra)
	return &clone
}

// shareInFlightVerification is for verifiers that depend only on the token.
// Only overlapping requests can share a lookup. A later request must check
// with the issuer again, even if the previous identity has not expired.
func shareInFlightVerification(verify auth.TokenVerifier) auth.TokenVerifier {
	var mu sync.Mutex
	pending := make(map[[sha256.Size]byte]*tokenLookup)
	return func(ctx context.Context, token string, r *http.Request) (*auth.TokenInfo, error) {
		token = strings.TrimSpace(token)
		if token == "" {
			return verify(ctx, token, r)
		}
		key := sha256.Sum256([]byte(token))
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			mu.Lock()
			lookup := pending[key]
			if lookup == nil {
				lookup = &tokenLookup{done: make(chan struct{})}
				pending[key] = lookup
				mu.Unlock()
				defer func() {
					mu.Lock()
					delete(pending, key)
					close(lookup.done) // Publish the result to existing waiters.
					mu.Unlock()
				}()

				info, err := verify(ctx, token, r)
				if err != nil {
					if ctx.Err() == nil {
						lookup.err = err
					}
					return nil, err
				}
				if info != nil {
					lookup.info = cloneTokenInfo(info)
					delete(lookup.info.Extra, tokenInfoTripsyTokenKey)
				}
				return info, nil
			}
			mu.Unlock()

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
			if lookup.info == nil || !time.Now().Before(lookup.info.Expiration) {
				// Retry if the initiating request was canceled or the token expired.
				continue
			}
			info := cloneTokenInfo(lookup.info)
			if info.Extra == nil {
				info.Extra = make(map[string]any)
			}
			info.Extra[tokenInfoTripsyTokenKey] = token
			return info, nil
		}
	}
}
