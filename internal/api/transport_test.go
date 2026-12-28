package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Wait for all requests to arrive before replying, so each HTTP/1.1 wave
// needs a separate connection for each active request.
func TestParallelClientsReuseConnections(t *testing.T) {
	const parallel = 6
	var opened, requests atomic.Int64
	var ready [3]chan struct{}
	for i := range ready {
		ready[i] = make(chan struct{})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 1 || r.Header.Get("Authorization") != "Token "+r.URL.Query().Get("account") || r.Header.Get("Cookie") != "" {
			t.Error("unexpected protocol or credentials")
		}
		n := requests.Add(1)
		gate := ready[(n-1)/parallel]
		if n%parallel == 0 {
			close(gate)
		}
		select {
		case <-gate:
		case <-ctx.Done():
			t.Error("parallel requests did not arrive")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "test"})
		io.WriteString(w, `{"ok":true}`)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	for wave := range ready {
		var clients sync.WaitGroup
		for i := range parallel {
			clients.Go(func() {
				account := fmt.Sprintf("user-%d-%d", wave, i)
				c := NewClient(srv.URL, account)
				if _, err := c.Request(ctx, http.MethodGet, "/v1/me?account="+account, nil, nil); err != nil {
					t.Error(err)
				}
			})
		}
		clients.Wait()
	}
	if requests.Load() != int64(len(ready)*parallel) || opened.Load() != parallel {
		t.Fatalf("made %d requests on %d connections, want %d on %d", requests.Load(), opened.Load(), len(ready)*parallel, parallel)
	}
}

func TestClientTransportKeepsHTTP2(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Errorf("got %s, want HTTP/2", r.Proto)
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	c := NewClient(srv.URL, "token")
	pool, ok := c.HTTPClient.Transport.(*http.Transport)
	if !ok || pool == http.DefaultTransport || pool.MaxIdleConns <= 0 || pool.IdleConnTimeout <= 0 || c.HTTPClient.Timeout != time.Minute {
		t.Fatal("expected a separate bounded pool with client and idle timeouts")
	}
	// Trust only the loopback server without changing the shared transport.
	transport := pool.Clone()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	c.HTTPClient.Transport = transport
	defer transport.CloseIdleConnections()
	if _, err := c.Request(t.Context(), http.MethodGet, "/v1/me", nil, nil); err != nil {
		t.Fatal(err)
	}
}

// Each iteration includes a cold start and 23 follow-up groups. Model the
// connection setup delay once per socket without serializing server accepts.
func BenchmarkParallelClients(b *testing.B) {
	type setupKey struct{}
	for _, delay := range []time.Duration{0, 40 * time.Millisecond} {
		b.Run(delay.String(), func(b *testing.B) {
			var opened atomic.Int64
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Context().Value(setupKey{}).(*atomic.Bool).CompareAndSwap(false, true) {
					time.Sleep(delay)
				}
				time.Sleep(3 * time.Millisecond)
				io.WriteString(w, `{"results":[{"id":1,"name":"Rome"}]}`)
			}))
			srv.Config.ConnContext = func(ctx context.Context, _ net.Conn) context.Context {
				opened.Add(1)
				return context.WithValue(ctx, setupKey{}, new(atomic.Bool))
			}
			srv.Start()
			defer srv.Close()
			for b.Loop() {
				NewClient(srv.URL, "").HTTPClient.CloseIdleConnections()
				for range 24 {
					var clients sync.WaitGroup
					for range 6 {
						clients.Go(func() {
							if _, err := NewClient(srv.URL, "test").RequestAllPages(b.Context(), http.MethodGet, "/v2/trip/1/activities/", nil, nil); err != nil {
								b.Error(err)
							}
						})
					}
					clients.Wait()
				}
			}
			b.ReportMetric(float64(opened.Load())/float64(b.N), "connections/op")
		})
	}
}
