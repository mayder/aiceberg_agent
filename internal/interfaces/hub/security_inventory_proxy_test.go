package hub

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/inventoryrelay"
)

func TestSecurityInventoryProxyAuthenticatesBothHTTPSHopsAndPreservesReceipts(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		issued := r.Header.Get(inventoryrelay.TimeHeader)
		expected := inventoryrelay.Proof("fixture-hub-secret", r, r.URL.Path, issued, body)
		if r.TLS == nil || issued == "" || r.Header.Get(inventoryrelay.ProofHeader) != expected ||
			r.Header.Get("Authorization") != "Token relay-fixture" || r.Header.Get("X-Agent-Identity") != "identity-fixture" {
			t.Error("upstream did not receive the original relay identity and the HUB proof")
		}
		switch r.URL.Path {
		case inventoryrelay.Path + "/bindings":
			if r.Method != http.MethodGet || r.URL.RawQuery != "after_asset=72&after_instance=host&after_source=dpkg" || len(body) != 0 {
				t.Error("binding cursor was altered")
			}
			_, _ = io.WriteString(w, `{"status":"ok","bindings":[],"next":null}`)
		case inventoryrelay.Path + "/claim":
			if r.Method != http.MethodPost || string(body) != `{"claim_id":"fixture"}` {
				t.Error("claim body was altered")
			}
			_, _ = io.WriteString(w, `{"status":"claimed"}`)
		default:
			if r.URL.Path != inventoryrelay.Path || string(body) != `{"page":2}` || r.Header.Get(inventoryrelay.ClaimHeader) != "fixture-claim" {
				t.Error("page or claim was altered")
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"status":"page_stored","missing_pages":[1]}`)
		}
	}))
	defer upstream.Close()
	cfg := config.Config{APIBaseURL: upstream.URL, AgentMode: "hub", Agent: config.AgentCfg{Token: "fixture-hub-secret"}}
	mux := http.NewServeMux()
	slots := make(chan struct{}, 1)
	mux.HandleFunc(inventoryrelay.Path, securityInventoryProxy(cfg, upstream.Client(), slots, inventoryrelay.Path, http.MethodPost, 64))
	mux.HandleFunc(inventoryrelay.Path+"/claim", securityInventoryProxy(cfg, upstream.Client(), slots, inventoryrelay.Path+"/claim", http.MethodPost, 64))
	mux.HandleFunc(inventoryrelay.Path+"/bindings", securityInventoryProxy(cfg, upstream.Client(), slots, inventoryrelay.Path+"/bindings", http.MethodGet, 0))
	hub := httptest.NewTLSServer(mux)
	defer hub.Close()
	for _, tc := range []struct {
		method, route, payload, reply string
		status                        int
	}{
		{http.MethodGet, "/bindings?after_asset=72&after_instance=host&after_source=dpkg", "", `{"status":"ok","bindings":[],"next":null}`, 200},
		{http.MethodPost, "/claim", `{"claim_id":"fixture"}`, `{"status":"claimed"}`, 200},
		{http.MethodPost, "", `{"page":2}`, `{"status":"page_stored","missing_pages":[1]}`, 202},
	} {
		request, err := http.NewRequestWithContext(t.Context(), tc.method, hub.URL+inventoryrelay.Path+tc.route, strings.NewReader(tc.payload))
		if err != nil {
			t.Fatal(err)
		}
		setInventoryFixtureHeaders(request)
		request.Header.Set(inventoryrelay.ProofHeader, "untrusted-incoming-proof")
		response, err := hub.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil || response.StatusCode != tc.status || string(body) != tc.reply ||
			response.Header.Get("Cache-Control") != "no-store, private" {
			t.Fatalf("HUB changed receipt at %s: HTTP %d, %v", tc.route, response.StatusCode, err)
		}
	}
}

func TestSecurityInventoryProxyRejectsUntrustedIngressAndUnregisteredRoutes(t *testing.T) {
	cfg := config.Config{APIBaseURL: "https://api.example.invalid", AgentMode: "hub",
		HubListenAddr: "127.0.0.1:9090", HubInventoryLoopbackProxy: true, Agent: config.AgentCfg{Token: "fixture-hub-secret"}}
	disabled := httptest.NewRecorder()
	NewHandler(cfg, nil, testHubLogger{}, nil).ServeHTTP(disabled, httptest.NewRequest(http.MethodPost, inventoryrelay.Path, nil))
	if disabled.Code != http.StatusNotFound {
		t.Fatal("inventory proxy must default to disabled")
	}
	cfg.HubInventoryProxy = true
	handler := NewHandler(cfg, nil, testHubLogger{}, nil)
	for _, tc := range []struct {
		target, remote, proto string
		code                  int
	}{
		{"http://hub" + inventoryrelay.Path, "192.0.2.1:9999", "https", 403},
		{"http://hub" + inventoryrelay.Path, "127.0.0.1:9999", "http", 403},
		{"https://hub" + inventoryrelay.Path + "?bad=1", "127.0.0.1:9999", "", 403},
		{"https://hub" + inventoryrelay.Path + "/unknown", "127.0.0.1:9999", "", 404},
	} {
		request := httptest.NewRequest(http.MethodPost, tc.target, nil)
		request.RemoteAddr = tc.remote
		request.Header.Set("X-Forwarded-Proto", tc.proto)
		setInventoryFixtureHeaders(request)
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, request)
		if reply.Code != tc.code {
			t.Fatalf("unexpected ingress status: got %d want %d", reply.Code, tc.code)
		}
	}
	request := httptest.NewRequest(http.MethodPost, "http://hub"+inventoryrelay.Path, nil)
	request.RemoteAddr = "127.0.0.1:9999"
	request.Header.Set("X-Forwarded-Proto", "https")
	if !inventoryProxyTLS(cfg, request) {
		t.Fatal("explicit loopback TLS terminator was refused")
	}
	cfg.HubListenAddr = ":9090"
	if inventoryProxyTLS(cfg, request) {
		t.Fatal("public listener should not accept proxy-provided TLS claims")
	}
}

func setInventoryFixtureHeaders(r *http.Request) {
	r.Header.Set("Authorization", "Token relay-fixture")
	r.Header.Set("X-Agent-Identity", "identity-fixture")
	r.Header.Set(inventoryrelay.ClaimHeader, "fixture-claim")
}
