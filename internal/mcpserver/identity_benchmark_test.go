package mcpserver

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func BenchmarkHostedIdentityResponses(b *testing.B) {
	for _, tc := range []struct{ name, body string }{
		{"normal", `{"sub":"42","name":"Example","email":"me@example.com"}`},
		{"profile", `{"sub":"42","exp":2208988800,"email":"user@example.com","name":"Example","first_name":"John","last_name":"Smith","gender":null,"birthday":"1998-01-01","currency":"USD","timezone":"America/Sao_Paulo","city":"Sao Paulo","profile_url":"https://images.example.com/img.png","verified":true,"language":"en","locale":"en-US","updated_at":"2026-08-01T23:00:00Z","created_at":"2025-07-03T21:00:00Z","membership":"active","address":"","organization":"Example","mobile":null,"status":"active","avatar":null,"alerts":true,"marketing":false,"dark_mode":true,"first_day":"Monday","time_format":24,"distance_unit":"km","temperature_unit":"C"}`},
		{"trailing", `{"sub":"42"}{"sub":"43"}`},
		{"large", `{"sub":"42","unused":"` + strings.Repeat("a", 8<<20) + `"}`},
		{"nested", `{"sub":"42","unused":[` + strings.Repeat(`{"id":1},`, 100000) + `null]}`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var hits, accepted atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			verify := HostedTokenVerifier(srv.URL, srv.URL+"/userinfo")
			for b.Loop() {
				info, err := verify(b.Context(), "example", nil)
				if info != nil && err == nil {
					accepted.Add(1)
				}
			}
			b.ReportMetric(float64(hits.Load())/float64(b.N), "calls/op")
			b.ReportMetric(float64(accepted.Load())/float64(b.N), "accepted/op")
		})
	}
}

// A 206 response cannot establish identity, even with a complete JSON object.
func BenchmarkHostedPartialIdentity(b *testing.B) {
	var payload bytes.Buffer
	writer, _ := gzip.NewWriterLevel(&payload, gzip.BestSpeed)
	io.WriteString(writer, `{"sub":"42","unused":"`)
	io.WriteString(writer, strings.Repeat("x", 32<<20))
	io.WriteString(writer, `"}`)
	if err := writer.Close(); err != nil {
		b.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusPartialContent)
		w.Write(payload.Bytes())
	}))
	defer srv.Close()
	verify := HostedTokenVerifier(srv.URL, srv.URL+"/userinfo")
	for b.Loop() {
		if info, err := verify(b.Context(), "example", nil); info != nil || err == nil {
			b.Fatal("accepted partial response")
		}
	}
}
