package hub

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/httpx"
	"github.com/you/aiceberg_agent/internal/common/inventoryrelay"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func registerSecurityInventoryProxy(mux *http.ServeMux, cfg config.Config) {
	if cfg.Mode() != "hub" || !cfg.HubInventoryProxy || cfg.Agent.Token == "" ||
		!httpx.VerifiedHTTPS(cfg.APIEndpoint(inventoryrelay.Path), cfg.TLSInsecureSkip) {
		return
	}
	client := httpx.NewClient(cfg, 8*time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	slots := make(chan struct{}, 8)
	mux.HandleFunc(inventoryrelay.Path, securityInventoryProxy(cfg, client, slots, inventoryrelay.Path, http.MethodPost, securityinventory.MaxPageBytes))
	mux.HandleFunc(inventoryrelay.Path+"/claim", securityInventoryProxy(cfg, client, slots, inventoryrelay.Path+"/claim", http.MethodPost, 2048))
	mux.HandleFunc(inventoryrelay.Path+"/bindings", securityInventoryProxy(cfg, client, slots, inventoryrelay.Path+"/bindings", http.MethodGet, 0))
}

func securityInventoryProxy(cfg config.Config, client *http.Client, slots chan struct{}, path, method string, maxBody int64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			w.Header().Set("Allow", method)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !inventoryProxyTLS(cfg, r) || !inventoryProxyQuery(r) {
			http.Error(w, "inventory forwarding denied", http.StatusForbidden)
			return
		}
		if r.Header.Get("Authorization") == "" || r.Header.Get("X-Agent-Identity") == "" ||
			(path == inventoryrelay.Path && r.Header.Get(inventoryrelay.ClaimHeader) == "") {
			http.Error(w, "relay authorization required", http.StatusUnauthorized)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.Header().Set("Retry-After", "30")
			http.Error(w, "inventory forwarding busy", http.StatusServiceUnavailable)
			return
		}
		control := http.NewResponseController(w)
		_ = control.SetReadDeadline(time.Now().Add(8 * time.Second))
		body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
		_ = control.SetReadDeadline(time.Time{})
		if err != nil || int64(len(body)) > maxBody {
			http.Error(w, "invalid inventory body", http.StatusBadRequest)
			return
		}
		forwardInventory(w, r, client, cfg, path, body)
	}
}

func forwardInventory(w http.ResponseWriter, r *http.Request, client *http.Client, cfg config.Config, path string, body []byte) {
	const maxReply = 64 * 1024
	request, err := http.NewRequestWithContext(r.Context(), r.Method, cfg.APIEndpoint(path), bytes.NewReader(body))
	if err != nil {
		http.Error(w, "inventory upstream unavailable", http.StatusBadGateway)
		return
	}
	request.URL.RawQuery = r.URL.RawQuery
	for _, field := range []string{"Authorization", "X-Agent-Identity", inventoryrelay.ClaimHeader} {
		if value := r.Header.Get(field); value != "" {
			request.Header.Set(field, value)
		}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	issued := strconv.FormatInt(time.Now().Unix(), 10)
	request.Header.Set(inventoryrelay.TimeHeader, issued)
	request.Header.Set(inventoryrelay.ProofHeader, inventoryrelay.Proof(cfg.Agent.Token, request, path, issued, body))
	response, err := client.Do(request)
	if err != nil {
		http.Error(w, "inventory upstream unavailable", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxReply+1))
	if err != nil || len(raw) > maxReply || (response.StatusCode >= 300 && response.StatusCode < 400) {
		http.Error(w, "invalid inventory upstream response", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store, private")
	w.WriteHeader(response.StatusCode)
	_, _ = w.Write(raw)
}

func inventoryProxyTLS(cfg config.Config, request *http.Request) bool {
	if request.TLS != nil {
		return true
	}
	listenHost, _, listenErr := net.SplitHostPort(cfg.HubListenAddr)
	peerHost, _, peerErr := net.SplitHostPort(request.RemoteAddr)
	protocol := request.Header.Values("X-Forwarded-Proto")
	return cfg.HubInventoryLoopbackProxy && listenErr == nil && peerErr == nil &&
		net.ParseIP(listenHost).IsLoopback() && net.ParseIP(peerHost).IsLoopback() &&
		len(protocol) == 1 && protocol[0] == "https"
}

func inventoryProxyQuery(request *http.Request) bool {
	if len(request.URL.RawQuery) > 1024 || request.URL.ForceQuery {
		return false
	}
	if request.URL.RawQuery == "" {
		return true
	}
	if request.Method != http.MethodGet {
		return false
	}
	values, err := url.ParseQuery(request.URL.RawQuery)
	return err == nil && len(values) == 3 && len(values["after_asset"]) == 1 &&
		len(values["after_source"]) == 1 && len(values["after_instance"]) == 1
}
