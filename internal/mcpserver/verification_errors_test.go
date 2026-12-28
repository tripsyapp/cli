package mcpserver

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/tripsyapp/cli/v2/internal/api"
)

func BenchmarkVerifierResponseBody(b *testing.B) {
	for _, tt := range []struct {
		name   string
		status int
		size   int
	}{
		{"success", 200, 0},
		{"fallback-small", 401, 32},
		{"fallback", 401, 64 << 10},
		{"forbidden", 403, 64 << 10},
		{"outage", 503, 64 << 10},
		{"outage-large", 503, 1 << 20},
	} {
		b.Run(tt.name, func(b *testing.B) {
			var userInfo, profile atomic.Int64
			body := `{"sub":"verified"}`
			if tt.size > 0 {
				body = `{"detail":"` + strings.Repeat("x", tt.size-len(`{"detail":""}`)) + `"}`
			}
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/userinfo" {
					userInfo.Add(1)
					w.WriteHeader(tt.status)
					io.WriteString(w, body)
					return
				}
				profile.Add(1)
				io.WriteString(w, `{"id":42}`)
			}))
			defer provider.Close()
			verify := HostedTokenVerifier(provider.URL, provider.URL+"/userinfo")
			for b.Loop() {
				info, err := verify(b.Context(), "synthetic", nil)
				if tt.status == 503 {
					if info != nil || err == nil {
						b.Fatal("expected failure")
					}
				} else if info == nil || err != nil {
					b.Fatal("expected successful verification")
				}
			}
			b.ReportMetric(float64(userInfo.Load())/float64(b.N), "issuer/op")
			b.ReportMetric(float64(profile.Load())/float64(b.N), "fallback/op")
		})
	}
}

func TestVerifierDoesNotRetainErrorBody(t *testing.T) {
	const secret = "private marker"
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"detail":"`+secret+`"}`)
	}))
	defer provider.Close()
	for _, verify := range []auth.TokenVerifier{HostedTokenVerifier(provider.URL, provider.URL+"/userinfo"), BearerTokenVerifier(provider.URL)} {
		info, err := verify(t.Context(), "synthetic", nil)
		var upstream *api.Error
		if info != nil || !errors.As(err, &upstream) || upstream.StatusCode != http.StatusServiceUnavailable {
			t.Fatal("expected a status-only verification failure")
		}
		if upstream.Raw != nil || upstream.Data != nil || strings.Contains(err.Error(), secret) {
			t.Errorf("verifier retained %d bytes of upstream diagnostics", len(upstream.Raw))
		}
	}
}

func TestVerifierFallbackAfterDrainingError(t *testing.T) {
	for _, tt := range []struct {
		name                string
		status              int
		truncated, fallback bool
	}{
		{"rejected", 401, false, true},
		{"forbidden", 403, false, true},
		{"dropped rejection", 401, true, false},
		{"dropped forbidden", 403, true, false},
		{"issuer outage", 503, false, false},
		{"expired", 200, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var issuer, profile atomic.Int64
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/userinfo" {
					issuer.Add(1)
					if tt.truncated {
						w.Header().Set("Content-Length", "1024")
					}
					w.WriteHeader(tt.status)
					io.WriteString(w, `{"sub":"expired","exp":1}`)
					return
				}
				profile.Add(1)
				io.WriteString(w, `{"id":42}`)
			}))
			defer provider.Close()
			verify := HostedTokenVerifier(provider.URL, provider.URL+"/userinfo")
			info, err := verify(t.Context(), "synthetic", nil)
			if tt.fallback {
				if err != nil || info == nil || info.UserID != "42" || profile.Load() != 1 {
					t.Error("expected one successful Tripsy fallback")
				}
			} else if err == nil || info != nil || profile.Load() != 0 {
				t.Error("expected rejection without fallback")
			}
			if tt.truncated && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Error("lost response truncation error")
			}
			if issuer.Load() != 1 {
				t.Error("expected one issuer request")
			}
		})
	}
}
