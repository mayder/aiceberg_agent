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
	upstream, state, setPolicy := newInventoryWebBridge(t, root)
	defer upstream.Close()
	presence := func() int { return state().Presence }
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
	if !ok || len(bindings) != 8 {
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
	if result["status"] != "page_stored" || presence() != 0 || state().StoredBodies != 1 {
		t.Fatal("Web projected before receipt of all pages")
	}
	verifyInventoryBridgePause(t, send, state, setPolicy, pages[0], claim)
	var accepted inventoryWebBridgeSurface
	for attempt := range 2 {
		result = send(http.MethodPost, "", pages[0], http.StatusOK)
		current := state().surface(header.Surface)
		if result["status"] != "apply" || presence() != securityinventory.MaxPageItems+1 ||
			current.AcceptedRevision != 1 || current.PendingSince == nil || current.SOCPendingSince == nil {
			t.Fatal("baseline or its retry did not preserve exactly one projected inventory")
		}
		if attempt == 0 {
			accepted = current
		} else if *current.PendingSince != *accepted.PendingSince || *current.SOCPendingSince != *accepted.SOCPendingSince {
			t.Fatal("the retry must preserve both durable signals")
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
	for _, capture := range inventoryBridgePackageCaptures(t) {
		t.Run(capture.Surface.Instance, func(t *testing.T) {
			send := func(method, path string, data any, expected int) map[string]any {
				return sendInventoryThroughHub(t, proxy, relay, method, inventoryrelay.Path+path, data, claim, expected)
			}
			verifyInventoryBridgePackage(t, send, scope, claim, state, capture)
		})
	}
	if state().StoredBodies != 0 {
		t.Fatal("accepted inventory left raw pages in staging")
	}
}

func verifyInventoryBridgePause(t *testing.T, send func(string, string, any, int) map[string]any,
	state func() inventoryWebBridgeState, setPolicy func(bool), page securityinventory.Page, claim string) {
	t.Helper()
	setPolicy(false)
	for _, call := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/bindings", nil},
		{http.MethodPost, "/claim", map[string]any{
			"scope": page.Scope, "generation": page.Generation, "source": page.Surface.Source,
			"instance": page.Surface.Instance, "claim_id": claim,
		}},
		{http.MethodPost, "", page},
	} {
		if result := send(call.method, call.path, call.body, http.StatusForbidden); result["status"] != "inventory_disabled" {
			t.Fatalf("HUB did not preserve the Web policy refusal for %s", call.path)
		}
	}
	if paused := state(); paused.Presence != 0 || paused.StoredBodies != 1 || paused.surface(page.Surface).AcceptedRevision != 0 {
		t.Fatal("paused policy must preserve the staged page without accepting the revision")
	}
	setPolicy(true)
}

func inventoryBridgePackageCaptures(t *testing.T) []securityinventory.Capture {
	t.Helper()
	var captures []securityinventory.Capture
	for _, runtime := range []string{"docker", "containerd"} {
		for _, ecosystem := range []string{"dpkg", "rpm"} {
			version := "3.0.2-1"
			if ecosystem == "rpm" {
				version = "1:3.0.2-1.el9"
			}
			captures = append(captures, inventoryBridgeCapture("container_inventory",
				runtime+"-"+ecosystem+"."+strings.Repeat("A", 43), ecosystem, "openssl", version, ""))
		}
	}
	module := inventoryBridgeCapture("php_runtime", "modules", "php_runtime", "php-module-opcache",
		"sha256:"+strings.Repeat("a", 64), "fpm")
	if path := os.Getenv("AICEBERG_TEST_PHP_MODULES_SNAPSHOT"); path != "" {
		module = readBridgeModulesFixture(t, path)
	}
	return append(captures, module)
}

func readBridgeModulesFixture(t *testing.T, path string) securityinventory.Capture {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		t.Fatalf("invalid controlled module snapshot file: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Format  string                    `json:"format"`
		Capture securityinventory.Capture `json:"capture"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil || fixture.Format != "aiceberg-php-runtime.v1" ||
		fixture.Capture.Surface.Source != "php_runtime" || fixture.Capture.Surface.Instance != "modules" ||
		fixture.Capture.Coverage != "complete" || len(fixture.Capture.Items) < 2 {
		t.Fatalf("snapshot is not a complete PHP module capture: %v", err)
	}
	return fixture.Capture
}

func inventoryBridgeCapture(source, instance, ecosystem, name, version, sapi string) securityinventory.Capture {
	capture := securityinventory.Capture{
		Surface:    securityinventory.Surface{Source: source, Instance: instance, OS: "linux", OSRelease: "unknown", Architecture: "unknown"},
		CapturedAt: time.Now().UTC(), Coverage: "complete",
	}
	for id := 1; id <= 2; id++ {
		capture.Items = append(capture.Items, securityinventory.Item{InstallationID: fmt.Sprintf("%064x", id),
			Operation: "present", Ecosystem: ecosystem, NativeName: name, NativeVersion: version, SAPI: sapi, Architecture: "arm64"})
	}
	return capture
}

func verifyInventoryBridgePackage(t *testing.T, send func(string, string, any, int) map[string]any,
	scope securityinventory.Scope, claim string, state func() inventoryWebBridgeState, capture securityinventory.Capture) {
	t.Helper()
	surface := capture.Surface
	before := state().Presence
	installed := len(capture.Items)
	claimed := send(http.MethodPost, "/claim", map[string]any{
		"scope": scope, "generation": 1, "source": surface.Source, "instance": surface.Instance, "claim_id": claim,
	}, http.StatusOK)
	if claimed["status"] != "claimed" {
		t.Fatal("Web rejected the authorized surface")
	}
	producer := securityinventory.ProducerState{Binding: securityinventory.Binding{
		Scope: scope, Source: surface.Source, Instance: surface.Instance, Generation: 1,
	}}
	sendBridgeCapture(t, send, &producer, capture, "baseline", "apply", true)
	if state().Presence != before+installed {
		t.Fatal("baseline or replay did not retain the inventory")
	}

	capture.Items = capture.Items[1:]
	sendBridgeCapture(t, send, &producer, capture, "delta", "apply", false)
	current := state().surface(surface)
	if state().Presence != before+installed-1 || current.AcceptedRevision != 2 || current.PendingSince == nil || current.SOCPendingSince == nil {
		t.Fatalf("delta did not preserve one installation and both durable signals: %+v", current)
	}

	capture.Items, capture.Coverage, capture.Reason = nil, "unavailable", "collector_error"
	sendBridgeCapture(t, send, &producer, capture, "baseline", "coverage_only", true)
	unavailable := state().surface(surface)
	if state().Presence != before+installed-1 || unavailable.AcceptedRevision != 2 || unavailable.CoverageRevision != 3 ||
		unavailable.Coverage != "unavailable" || !sameBridgePending(current, unavailable) {
		t.Fatalf("coverage-only retry changed the accepted projection or pending signals: %+v", unavailable)
	}
}

func sameBridgePending(first, second inventoryWebBridgeSurface) bool {
	return first.PendingSince != nil && second.PendingSince != nil && *first.PendingSince == *second.PendingSince &&
		first.SOCPendingSince != nil && second.SOCPendingSince != nil && *first.SOCPendingSince == *second.SOCPendingSince
}

func sendBridgeCapture(t *testing.T, send func(string, string, any, int) map[string]any,
	producer *securityinventory.ProducerState, capture securityinventory.Capture, kind, status string, replay bool) {
	t.Helper()
	id := fmt.Sprintf("inventory-surface-fixture-%02d", producer.LastIssued+1)
	staged, err := producer.Stage(capture, id, false)
	if err != nil || !staged || len(producer.Pending) != 1 || producer.Pending[0].Kind != kind {
		t.Fatalf("could not stage the expected %s: %v", kind, err)
	}
	page := producer.Pending[0]
	if result := send(http.MethodPost, "", page, http.StatusOK); result["status"] != status {
		t.Fatalf("Web returned %v, expected %s", result["status"], status)
	}
	if replay {
		if result := send(http.MethodPost, "", page, http.StatusOK); result["status"] != status {
			t.Fatalf("retry returned %v, expected %s", result["status"], status)
		}
	}
	if err := producer.Resolve(page.Header, status); err != nil {
		t.Fatalf("producer could not confirm Web receipt: %v", err)
	}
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

type inventoryWebBridgeSurface struct {
	Source           string  `json:"source"`
	Instance         string  `json:"instance"`
	AcceptedRevision int     `json:"accepted_revision"`
	CoverageRevision int     `json:"coverage_revision"`
	Coverage         string  `json:"coverage"`
	PendingSince     *string `json:"pending_since"`
	SOCPendingSince  *string `json:"soc_pending_since"`
}

type inventoryWebBridgeState struct {
	Presence     int                         `json:"presence"`
	StoredBodies int                         `json:"stored_bodies"`
	Surfaces     []inventoryWebBridgeSurface `json:"surfaces"`
}

func (s inventoryWebBridgeState) surface(surface securityinventory.Surface) inventoryWebBridgeSurface {
	for _, row := range s.Surfaces {
		if row.Source == surface.Source && row.Instance == surface.Instance {
			return row
		}
	}
	return inventoryWebBridgeSurface{}
}

func newInventoryWebBridge(t *testing.T, root string) (*httptest.Server, func() inventoryWebBridgeState, func(bool)) {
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
	var lastState inventoryWebBridgeState
	exchange := func(input map[string]any) (inventoryWebBridgeReply, bool) {
		var reply inventoryWebBridgeReply
		err := json.NewEncoder(in).Encode(input)
		ok := err == nil && scanner.Scan() && json.Unmarshal(scanner.Bytes(), &reply) == nil && reply.Status >= 100
		return reply, ok
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		reply, ok := exchange(map[string]any{"method": r.Method, "path": r.URL.Path, "query": r.URL.RawQuery,
			"headers": headers, "body": string(body)})
		if !ok {
			t.Error("Web inventory bridge did not return a response")
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		lastState = reply.inventoryWebBridgeState
		w.WriteHeader(reply.Status)
		_, _ = w.Write(reply.Body)
	}))
	return server, func() inventoryWebBridgeState {
			mutex.Lock()
			defer mutex.Unlock()
			return lastState
		}, func(enabled bool) {
			mutex.Lock()
			defer mutex.Unlock()
			if reply, ok := exchange(map[string]any{"fixture_inventory_enabled": enabled}); !ok || reply.Status != http.StatusNoContent {
				t.Fatal("Web bridge failed to change the policy in its isolated database")
			}
		}
}

type inventoryWebBridgeReply struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
	inventoryWebBridgeState
}
