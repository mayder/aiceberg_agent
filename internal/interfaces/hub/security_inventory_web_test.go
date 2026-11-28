package hub

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/inventoryrelay"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func TestSecurityInventoryHubToWebRoundTrip(t *testing.T) {
	root := os.Getenv("AICEBERG_WEB_ROOT")
	if root == "" || os.Getenv("RUN_SECURITY_INVENTORY_HUB_WEB") != "true" {
		t.Skip("set AICEBERG_WEB_ROOT and RUN_SECURITY_INVENTORY_HUB_WEB=true")
	}
	upstream, presence := newInventoryWebBridge(t, root)
	defer upstream.Close()
	cfg := config.Config{APIBaseURL: upstream.URL, AgentMode: "hub", Agent: config.AgentCfg{Token: "fixture-hub"}}
	mux := http.NewServeMux()
	slots := make(chan struct{}, 1)
	mux.HandleFunc(inventoryrelay.Path, securityInventoryProxy(cfg, upstream.Client(), slots, inventoryrelay.Path, http.MethodPost, securityinventory.MaxPageBytes))
	mux.HandleFunc(inventoryrelay.Path+"/claim", securityInventoryProxy(cfg, upstream.Client(), slots, inventoryrelay.Path+"/claim", http.MethodPost, 2048))
	mux.HandleFunc(inventoryrelay.Path+"/bindings", securityInventoryProxy(cfg, upstream.Client(), slots, inventoryrelay.Path+"/bindings", http.MethodGet, 0))
	proxy := httptest.NewTLSServer(mux)
	defer proxy.Close()
	scope := securityinventory.Scope{ClientID: 3, AgentID: 18, AssetID: 72}
	claim := "0123456789abcdef0123456789abcdef"
	relay := config.Config{AgentMode: "relay", Agent: config.AgentCfg{Token: "fixture-relay"}, AgentClientID: 3, AgentID: 18}
	send := func(method, path string, data any, expected int) map[string]any {
		return sendInventoryThroughHub(t, proxy, relay, method, inventoryrelay.Path+path, data, claim, expected)
	}
	result := send(http.MethodGet, "/bindings", nil, http.StatusOK)
	bindings, ok := result["bindings"].([]any)
	if !ok || len(bindings) != 3 {
		t.Fatal("Web did not return the authorized relay bindings")
	}
	result = send(http.MethodPost, "/claim", map[string]any{
		"scope": scope, "generation": 1, "source": "rpm", "instance": "host", "claim_id": claim,
	}, http.StatusOK)
	if result["status"] != "claimed" {
		t.Fatal("Web did not accept relay generation")
	}
	header := securityinventory.Header{Kind: "baseline", Scope: scope, Surface: securityinventory.Surface{Source: "rpm",
		Instance: "host", OS: "linux", OSRelease: "9.6", Architecture: "arm64"}, CollectionID: "inventory-local-bridge",
		Generation: 1, Revision: 1, Coverage: "complete", CapturedAt: time.Now().UTC().Format("2006-01-02T15:04:05Z")}
	pages := bridgeInventoryPages(t, header)
	result = send(http.MethodPost, "", pages[1], http.StatusAccepted)
	if result["status"] != "page_stored" || presence() != 0 {
		t.Fatal("Web projected before receipt of all pages")
	}
	for range 2 {
		result = send(http.MethodPost, "", pages[0], http.StatusOK)
		if result["status"] != "apply" || presence() != securityinventory.MaxPageItems+1 {
			t.Fatal("baseline or its retry did not preserve exactly one projected inventory")
		}
	}
	header.Kind, header.Revision, header.BaseRevision, header.CollectionID = "delta", 2, 1, "inventory-local-delta"
	delta, err := securityinventory.BuildPages(header, []securityinventory.Item{
		{InstallationID: fmt.Sprintf("%064x", 1), Operation: "remove"},
	})
	if err != nil {
		t.Fatal(err)
	}
	result = send(http.MethodPost, "", delta[0], http.StatusOK)
	if result["status"] != "apply" || presence() != securityinventory.MaxPageItems {
		t.Fatal("delta did not change the Web projection by one installation")
	}
	verifyContainerdCoverage(t, send, scope, claim, presence)
	verifyContainerdImage(t, send, scope, claim, presence)
}

func verifyContainerdImage(t *testing.T, send func(string, string, any, int) map[string]any,
	scope securityinventory.Scope, claim string, presence func() int) {
	t.Helper()
	const instance = "containerd.workloads"
	result := send(http.MethodPost, "/claim", map[string]any{
		"scope": scope, "generation": 1, "source": "container_inventory", "instance": instance, "claim_id": claim,
	}, http.StatusOK)
	if result["status"] != "claimed" {
		t.Fatal("Web did not authorize the containerd namespace")
	}
	pages, err := securityinventory.BuildPages(securityinventory.Header{
		Kind: "baseline", Scope: scope, Generation: 1, Revision: 1,
		CollectionID: "inventory-containerd-manifest", CapturedAt: time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		Surface: securityinventory.Surface{Source: "container_inventory", Instance: instance,
			OS: "linux", OSRelease: "9.6", Architecture: "arm64"},
		Coverage: "complete",
	}, []securityinventory.Item{{
		InstallationID: strings.Repeat("a", 64), Operation: "present", Ecosystem: "oci",
		NativeName: "registry.example/fixture", NativeVersion: "sha256:" + strings.Repeat("b", 64), Architecture: "arm64",
	}})
	if err != nil || len(pages) != 1 {
		t.Fatalf("expected one image inventory page: %v", err)
	}
	for range 2 {
		result = send(http.MethodPost, "", pages[0], http.StatusOK)
		if result["status"] != "apply" || presence() != securityinventory.MaxPageItems+1 {
			t.Fatal("namespaced image did not preserve RPM and project exactly once")
		}
	}
}

func verifyContainerdCoverage(t *testing.T, send func(string, string, any, int) map[string]any,
	scope securityinventory.Scope, claim string, presence func() int) {
	t.Helper()
	result := send(http.MethodPost, "/claim", map[string]any{
		"scope": scope, "generation": 1, "source": "container_inventory", "instance": "containerd", "claim_id": claim,
	}, http.StatusOK)
	if result["status"] != "claimed" {
		t.Fatal("Web did not authorize containerd coverage")
	}
	pages, err := securityinventory.BuildPages(securityinventory.Header{
		Kind: "baseline", Scope: scope, Generation: 1, Revision: 1,
		CollectionID: "inventory-containerd-coverage", CapturedAt: time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		Surface: securityinventory.Surface{Source: "container_inventory", Instance: "containerd",
			OS: "linux", OSRelease: "9.6", Architecture: "arm64"},
		Coverage: "unavailable", Reason: "unsupported",
	}, nil)
	if err != nil || len(pages) != 1 {
		t.Fatalf("expected one coverage-only page: %v", err)
	}
	for range 2 {
		result = send(http.MethodPost, "", pages[0], http.StatusOK)
		if result["status"] != "coverage_only" || presence() != securityinventory.MaxPageItems {
			t.Fatal("containerd coverage or its retry altered the RPM projection")
		}
	}
}

func bridgeInventoryPages(t *testing.T, header securityinventory.Header) []securityinventory.Page {
	t.Helper()
	items := make([]securityinventory.Item, securityinventory.MaxPageItems+1)
	for index := range items {
		items[index] = securityinventory.Item{InstallationID: fmt.Sprintf("%064x", index+1), Operation: "present",
			Ecosystem: "rpm", NativeName: fmt.Sprintf("inventory-fixture-%d", index+1), NativeVersion: "1:8.4.23-3.el9", Architecture: "arm64"}
	}
	pages, err := securityinventory.BuildPages(header, items)
	if err != nil || len(pages) != 2 {
		t.Fatalf("expected two fixture pages: %v", err)
	}
	return pages
}

func sendInventoryThroughHub(t *testing.T, proxy *httptest.Server, relay config.Config, method, path string, data any,
	claim string, expected int) map[string]any {
	t.Helper()
	var raw []byte
	if data != nil {
		var err error
		raw, err = json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
	}
	request, err := http.NewRequestWithContext(t.Context(), method, proxy.URL+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Token "+relay.Agent.Token)
	request.Header.Set("X-Agent-Identity", relay.AgentIdentityHeader(""))
	request.Header.Set(inventoryrelay.ClaimHeader, claim)
	response, err := proxy.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	var result map[string]any
	if err != nil || response.StatusCode != expected || json.Unmarshal(body, &result) != nil {
		t.Fatalf("Web route %s returned HTTP %d, want %d: %s", path, response.StatusCode, expected, body)
	}
	return result
}

func newInventoryWebBridge(t *testing.T, root string) (*httptest.Server, func() int) {
	t.Helper()
	proc := exec.Command("php", filepath.Join(root, "common/tests/_support/security-inventory-relay-bridge.php"))
	in, err := proc.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := proc.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var diagnostics bytes.Buffer
	proc.Stderr = &diagnostics
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		if err := proc.Wait(); err != nil {
			t.Errorf("Web inventory bridge: %v: %s", err, diagnostics.String())
		}
	})
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 4096), 128*1024)
	var mutex sync.Mutex
	lastPresence := 0
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			headers := make(map[string]string)
			for _, name := range []string{"Authorization", "X-Agent-Identity", "Content-Type", inventoryrelay.ClaimHeader,
				inventoryrelay.ProofHeader, inventoryrelay.TimeHeader} {
				if value := r.Header.Get(name); value != "" {
					headers[name] = value
				}
			}
			mutex.Lock()
			defer mutex.Unlock()
			err = json.NewEncoder(in).Encode(map[string]any{"method": r.Method, "path": r.URL.Path, "query": r.URL.RawQuery,
				"headers": headers, "body": string(body)})
			var reply struct {
				Status   int             `json:"status"`
				Body     json.RawMessage `json:"body"`
				Presence int             `json:"presence"`
			}
			if err != nil || !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &reply) != nil || reply.Status < 100 {
				t.Error("Web inventory bridge did not return a response")
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			lastPresence = reply.Presence
			w.WriteHeader(reply.Status)
			_, _ = w.Write(reply.Body)
		})), func() int {
			mutex.Lock()
			defer mutex.Unlock()
			return lastPresence
		}
}
