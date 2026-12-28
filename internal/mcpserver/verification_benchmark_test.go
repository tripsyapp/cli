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
	for _, mode := range []string{"cold", "rejected", "unavailable", "truncated", "after1024"} {
		b.Run(mode, func(b *testing.B) {
			var hits atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "after1024" && r.Header.Get("Authorization") != "Bearer example" {
					fmt.Fprint(w, `{"sub":"42"}`)
					return
				}
				hits.Add(1)
				time.Sleep(50 * time.Millisecond)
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
			// Fill the old cache for comparisons. Setup is outside the timer.
			if mode == "after1024" {
				for i := range 1024 {
					if _, err := verify(b.Context(), strconv.Itoa(i), nil); err != nil {
						b.Fatal(err)
					}
				}
			}

			for b.Loop() {
				if mode == "cold" {
					verify = HostedTokenVerifier(srv.URL, srv.URL+"/userinfo")
				}
				var group sync.WaitGroup
				start := make(chan struct{})
				for range 24 {
					group.Go(func() {
						<-start
						info, err := verify(b.Context(), "example", nil)
						if mode == "cold" || mode == "after1024" {
							if err != nil || info == nil || info.UserID != "42" {
								b.Errorf("expected verified identity, got %v, %v", info, err)
							}
						} else if err == nil || info != nil {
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

// Preverify the credential once to measure the cost of rechecking later calls.
func BenchmarkVerifierSequential(b *testing.B) {
	for _, mode := range []string{"tripsy", "oauth", "hosted-tripsy"} {
		b.Run(mode, func(b *testing.B) {
			var hits atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				time.Sleep(50 * time.Millisecond)
				if r.URL.Path == "/userinfo" {
					if mode == "hosted-tripsy" {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					fmt.Fprint(w, `{"sub":"42"}`)
					return
				}
				fmt.Fprint(w, `{"id":42}`)
			}))
			defer srv.Close()
			verify := BearerTokenVerifier(srv.URL)
			if mode != "tripsy" {
				verify = HostedTokenVerifier(srv.URL, srv.URL+"/userinfo")
			}
			check := func() {
				info, err := verify(b.Context(), "example", nil)
				if err != nil || info == nil || info.UserID != "42" {
					b.Fatalf("expected verified identity, got %v, %v", info, err)
				}
			}
			check()
			hits.Store(0)
			for b.Loop() {
				check()
			}
			b.ReportMetric(float64(hits.Load())/float64(b.N), "requests/op")
		})
	}
}
