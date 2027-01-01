package agentless

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/entities"
)

func TestHTTPSStageTimingSingleProbe(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		time.Sleep(15 * time.Millisecond)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	original := http.DefaultTransport
	http.DefaultTransport = srv.Client().Transport
	defer func() { http.DefaultTransport = original }()
	job := entities.AgentlessJob{ClienteID: 3, AtivoID: 52, CheckID: 72, Tipo: "https", Endpoint: &entities.AgentlessEndpoint{Tipo: "url", Endereco: srv.URL + "/private?key=redacted"}}
	for i := 0; i < 2; i++ {
		obs := RunJob(t.Context(), job)
		raw, valid := obs.Payload["https_timing_v1"].(map[string]any)
		if !valid || len(raw) != 5 || raw["reused"] != (i == 1) || obs.Status != "ok" || hits.Load() != int32(i+1) {
			t.Fatal("missing timing or unexpected connection reuse")
		}
		var total int64
		for _, k := range []string{"acquire_us", "write_us", "wait_us", "headers_us"} {
			v, ok := raw[k].(int64)
			if !ok || v < 0 {
				t.Fatalf("invalid %s", k)
			}
			total += v
		}
		if raw["wait_us"].(int64) < 10000 || total/1000 > int64(obs.LatencyMs) || total/1000+1 < int64(obs.LatencyMs) {
			t.Fatal("stages outside measured latency")
		}
		data, err := json.Marshal(obs.Payload)
		if err != nil || strings.Contains(string(data), "redacted") || strings.Contains(string(data), "127.0.0.1") {
			t.Fatal("endpoint escaped into receipt")
		}
	}
	job.Endpoint.Endereco = srv.URL + "/redirect"
	redirected := RunJob(t.Context(), job)
	if _, exists := redirected.Payload["https_timing_v1"]; exists || redirected.Status != "ok" || hits.Load() != 4 {
		t.Fatal("mixed redirect stages")
	}
}

func TestHTTPSStageTimingRejectsAmbiguousAttempts(t *testing.T) {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://localhost", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"retry", "partial", "write_error", "inverted", "unverified", "duplicate_byte"} {
		t.Run(kind, func(t *testing.T) {
			m := &httpsTiming{}
			start := time.Now()
			req2 := m.trace(req)
			trace := httptrace.ContextClientTrace(req2.Context())
			resp := &http.Response{Request: req2, TLS: &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}}
			trace.GotConn(httptrace.GotConnInfo{})
			if kind == "retry" {
				trace.GotConn(httptrace.GotConnInfo{})
			}
			if kind == "inverted" {
				trace.GotFirstResponseByte()
			}
			info := httptrace.WroteRequestInfo{}
			if kind == "write_error" {
				info.Err = io.ErrUnexpectedEOF
			}
			trace.WroteRequest(info)
			if kind != "partial" && kind != "inverted" {
				trace.GotFirstResponseByte()
			}
			if kind == "duplicate_byte" {
				trace.GotFirstResponseByte()
			}
			if kind == "unverified" {
				resp.TLS.VerifiedChains = nil
			}
			payload := map[string]any{"status_code": 204}
			m.record(payload, resp, start, time.Now())
			if len(payload) != 1 || payload["status_code"] != 204 {
				t.Fatal("partial timing emitted or result changed")
			}
		})
	}
}
