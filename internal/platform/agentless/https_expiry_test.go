package agentless

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/entities"
)

func TestHTTPSObservationReportsLeafWithoutExtraRequest(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	transport := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	defer func() { http.DefaultTransport = transport }()
	job := entities.AgentlessJob{ClienteID: 3, AtivoID: 52, CheckID: 72, Tipo: "https", Endpoint: &entities.AgentlessEndpoint{Tipo: "url", Endereco: server.URL}}
	start := time.Now()
	obs := RunJob(t.Context(), job)
	end := time.Now()
	days, ok := obs.Payload["days_to_expire"].(int)
	remaining := func(at time.Time) int { return int(math.Floor(server.Certificate().NotAfter.Sub(at).Hours() / 24)) }
	if !ok || days > remaining(start) || days < remaining(end) || obs.Status != "ok" || hits.Load() != 1 || obs.Payload["status_code"] != http.StatusNoContent {
		t.Fatal("verified HTTPS response lost its measurement or repeated the request")
	}
	if len(obs.Payload) != 4 || obs.Payload["https_timing_v1"] == nil || obs.Payload["status"] != "204 No Content" {
		t.Fatal("unexpected HTTP metadata")
	}
	data, err := json.Marshal(obs)
	if err != nil || strings.Contains(string(data), server.Certificate().Issuer.String()) || !strings.Contains(string(data), `"days_to_expire":`+strconv.Itoa(days)) {
		t.Fatal("invalid receipt")
	}
	job.Tipo = "http"
	plainJob := RunJob(t.Context(), job)
	if _, has := plainJob.Payload["days_to_expire"]; has || plainJob.Status != "ok" || hits.Load() != 2 {
		t.Fatal("HTTP job acquired a certificate metric")
	}
	http.DefaultTransport = transport
	job.Tipo = "https"
	denied := RunJob(t.Context(), job)
	if _, has := denied.Payload["days_to_expire"]; has || denied.Status != "fail" || hits.Load() != 2 {
		t.Fatal("untrusted HTTPS emitted a value")
	}
}

func TestHTTPSCertificateDaysUseOnlyFirstVerifiedHandshake(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	end := now.Add(48 * time.Hour)
	leaf := &x509.Certificate{NotAfter: end}
	state := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
	origin := &http.Response{TLS: state, Request: &http.Request{}}
	other := &x509.Certificate{NotAfter: now.Add(30 * 24 * time.Hour)}
	redirect := &http.Response{TLS: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{other}, VerifiedChains: [][]*x509.Certificate{{other}}}, Request: &http.Request{Response: origin}}
	for _, tc := range []struct {
		step time.Duration
		want int
	}{{0, 2}, {time.Second, 1}, {48 * time.Hour, 0}, {48*time.Hour + time.Second, -1}} {
		result := map[string]any{}
		addHTTPSExpiry(result, redirect, now.Add(tc.step))
		if len(result) != 1 || result["days_to_expire"] != tc.want {
			t.Fatalf("offset %s: %v", tc.step, result)
		}
	}
	for _, conn := range []*tls.ConnectionState{nil, {}, {PeerCertificates: []*x509.Certificate{leaf}}, {VerifiedChains: [][]*x509.Certificate{{}}}} {
		origin.TLS = conn
		result := map[string]any{}
		addHTTPSExpiry(result, redirect, now)
		if len(result) != 0 {
			t.Fatal("inferred a duration without the origin certificate")
		}
	}
}
