package mcpserver

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Each operation is a burst of 24 requests with one credential. The upstream
// delay makes overlapping requests reproducible without timing assertions.
func BenchmarkHostedVerifierBurst(b *testing.B) {
	for _, mode := range []string{"success", "rejected", "unavailable", "truncated", "full"} {
		b.Run(mode, func(b *testing.B) {
			var hits atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "full" && r.Header.Get("Authorization") != "Bearer example" {
					fmt.Fprint(w, `{"sub":"42"}`)
					return
				}
				hits.Add(1)
				time.Sleep(25 * time.Millisecond)
				switch mode {
				case "rejected":
					w.WriteHeader(http.StatusUnauthorized)
				case "unavailable":
					w.WriteHeader(http.StatusServiceUnavailable)
				case "truncated":
					w.Header().Set("Content-Length", "40")
					fmt.Fprint(w, "{")
				default:
					fmt.Fprint(w, `{"sub":"42"}`)
				}
			}))
			defer srv.Close()
			verify := HostedTokenVerifier(srv.URL, srv.URL+"/userinfo")
			if mode == "full" {
				for i := range maxCachedIdentities {
					if _, err := verify(b.Context(), strconv.Itoa(i), nil); err != nil {
						b.Fatal(err)
					}
				}
			}

			for b.Loop() {
				if mode == "success" {
					verify = HostedTokenVerifier(srv.URL, srv.URL+"/userinfo")
				}
				var group sync.WaitGroup
				start := make(chan struct{})
				for range 24 {
					group.Go(func() {
						<-start
						info, err := verify(b.Context(), "example", nil)
						if mode == "success" || mode == "full" {
							if err != nil || info == nil || info.UserID != "42" {
								b.Errorf("expected verified identity, got %v, %v", info, err)
							}
						} else if err == nil {
							b.Error("expected verification failure")
						}
					})
				}
				close(start)
				group.Wait()
			}
			b.ReportMetric(float64(hits.Load())/float64(b.N), "requests/op")
		})
	}
}
