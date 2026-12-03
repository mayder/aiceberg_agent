package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/data/local/securityinventorystate"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func TestSecurityInventoryDeliveryResumesDurablePagesOverHTTPS(t *testing.T) {
	t.Run("storage unavailable", func(t *testing.T) {
		verifyInventoryDeliveryResume(t, false, securityinventory.ErrDeliveryUnavailable)
	})
	t.Run("collection paused by policy", func(t *testing.T) {
		verifyInventoryDeliveryResume(t, true, securityinventory.ErrInventoryDisabled)
	})
}

func verifyInventoryDeliveryResume(t *testing.T, pauseOnSecondPage bool, wantError error) {
	t.Helper()
	store, file, binding := provisionInventoryFixture(t)
	capture := inventoryCaptureFixture()
	sink := &inventoryFixtureReceiver{seen: make(map[int][]byte), pauseOnSecondPage: pauseOnSecondPage}
	server := httptest.NewTLSServer(sink)
	t.Cleanup(server.Close)
	client := inventoryFixtureClient(server, binding, store.ClaimID())
	bindings, next, err := client.FetchBindings(t.Context(), nil)
	if err != nil || next != nil || len(bindings) != 1 || bindings[0].Binding != binding || bindings[0].Claimed {
		t.Fatalf("unexpected authorization plan: %v", err)
	}
	if err := client.ClaimBinding(t.Context(), binding); err != nil {
		t.Fatal(err)
	}
	if err := securityinventory.RunCycle(t.Context(), store, client, false, func(context.Context) (securityinventory.Capture, error) {
		return capture, nil
	}); !errors.Is(err, wantError) {
		t.Fatalf("expected %v and a preserved collection, got %v", wantError, err)
	}
	if pending, err := store.Pending(t.Context()); err != nil || len(pending) != 2 {
		t.Fatalf("expected a complete persisted collection: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = securityinventorystate.Open(file, binding)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if pauseOnSecondPage {
		verifyPausedInventoryPlan(t, client, binding, sink)
	}
	if err := inventoryFixtureClient(server, binding, store.ClaimID()).ClaimBinding(t.Context(), binding); err != nil {
		t.Fatalf("reopened claim should be idempotent: %v", err)
	}
	replacement := inventoryFixtureClient(server, binding, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err := replacement.ClaimBinding(t.Context(), binding); !errors.Is(err, securityinventory.ErrReconcile) {
		t.Fatalf("replacement claim must require new authorization: %v", err)
	}
	client = inventoryFixtureClient(server, binding, store.ClaimID())
	if err := securityinventory.RunCycle(t.Context(), store, client, false, func(context.Context) (securityinventory.Capture, error) {
		t.Fatal("retry must not repeat the capture")
		return securityinventory.Capture{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	unchanged, duplicate, attempts := sink.unchanged, sink.duplicate, sink.attempts
	sink.mu.Unlock()
	if !unchanged || !duplicate || attempts != 4 {
		t.Fatalf("expected identical first page after restart: attempts=%d", attempts)
	}
	items := capture.Items[1:]
	items[0].NativeVersion = "7:2.4.2-1"
	capture.CapturedAt = capture.CapturedAt.Add(time.Minute)
	capture.Items = append(items, inventoryFixtureItem(900))
	pages, err := store.Stage(t.Context(), capture, false)
	if err != nil || len(pages) != 1 || pages[0].Kind != "delta" || pages[0].BaseRevision != 1 || len(pages[0].Items) != 3 {
		t.Fatalf("unexpected delta after durable acknowledgement: %v", err)
	}
	got := pages[0].Items
	if got[0].Operation != "remove" || got[1].Operation != "update" || got[2].Operation != "install" {
		t.Fatalf("expected explicit remove, update and install: %+v", got)
	}
}

func verifyPausedInventoryPlan(t *testing.T, client *SecurityInventoryClient, binding securityinventory.Binding, sink *inventoryFixtureReceiver) {
	t.Helper()
	if _, _, err := client.FetchBindings(t.Context(), nil); !errors.Is(err, securityinventory.ErrInventoryDisabled) {
		t.Fatalf("paused policy must refuse the plan, got %v", err)
	}
	if err := client.ClaimBinding(t.Context(), binding); !errors.Is(err, securityinventory.ErrInventoryDisabled) {
		t.Fatalf("paused policy must refuse the claim, got %v", err)
	}
	sink.mu.Lock()
	sink.paused = false
	sink.mu.Unlock()
}

func TestSecurityInventoryCheckpointNeverRecreatesLostOrForeignState(t *testing.T) {
	store, file, binding := provisionInventoryFixture(t)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	older := binding
	older.Generation++
	if _, err := securityinventorystate.Open(file, older); err == nil {
		t.Fatal("other generation opened the existing checkpoint")
	}
	if _, err := securityinventorystate.Create(file, binding); err == nil {
		t.Fatal("provisioning overwrote checkpoint")
	}
	lost := filepath.Join(t.TempDir(), "lost.db")
	if _, err := securityinventorystate.Open(lost, binding); err == nil {
		t.Fatal("lost checkpoint reopened with its old generation")
	}
	if _, err := os.Stat(lost); !os.IsNotExist(err) {
		t.Fatalf("resume unexpectedly recreated a missing file: %v", err)
	}
}

func TestSecurityInventoryRelayWithoutVerifiedHubNeverFallsBackToCloud(t *testing.T) {
	binding := securityinventory.Binding{Scope: securityinventory.Scope{ClientID: 3, AgentID: 7, AssetID: 9},
		Source: "dpkg", Instance: "host", Generation: 2}
	cloud := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("relay fell back to cloud")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer cloud.Close()
	client := inventoryFixtureClient(cloud, binding, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	client.cfg.AgentMode = "relay"
	client.cfg.HubURL = "http://127.0.0.1"
	if _, err := client.SendPage(t.Context(), securityinventory.Page{Header: securityinventory.Header{Scope: binding.Scope}}); err == nil {
		t.Fatal("relay without verified HUB should not send inventory")
	}
}

type inventoryFixtureReceiver struct {
	mu                sync.Mutex
	seen              map[int][]byte
	attempts          int
	duplicate         bool
	unchanged         bool
	claimID           string
	pauseOnSecondPage bool
	paused            bool
}

func (s *inventoryFixtureReceiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Token fixture-inventory-auth" || r.Header.Get("X-Agent-Identity") == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.paused {
		writeInventoryFixtureDisabled(w)
		return
	}
	if r.URL.Path == securityInventoryPath+"/bindings" && r.Method == http.MethodGet {
		_, _ = io.WriteString(w, `{"status":"ok","bindings":[{"scope":{"client_id":3,"agent_id":7,"asset_id":9},"source":"dpkg","instance":"host","generation":2,"claimed":false}],"next":null}`)
		return
	}
	if r.URL.Path == securityInventoryPath+"/claim" && r.Method == http.MethodPost {
		var request struct {
			securityinventory.Binding
			Claim string `json:"claim_id"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Claim) != 32 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if s.claimID != "" && s.claimID != request.Claim {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"status":"inventory_claim_conflict"}`)
			return
		}
		s.claimID = request.Claim
		_ = json.NewEncoder(w).Encode(struct {
			securityinventory.Binding
			Status string `json:"status"`
		}{request.Binding, "claimed"})
		return
	}
	body, err := io.ReadAll(r.Body)
	var page securityinventory.Page
	if err != nil || json.Unmarshal(body, &page) != nil || r.Method != http.MethodPost || r.URL.Path != securityInventoryPath ||
		s.claimID == "" || r.Header.Get("X-Agent-Inventory-Claim") != s.claimID {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.attempts++
	if s.attempts == 2 {
		if s.pauseOnSecondPage {
			s.paused = true
			writeInventoryFixtureDisabled(w)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"status":"inventory_storage_unavailable"}`)
		return
	}
	if existing := s.seen[page.Page]; existing != nil {
		s.duplicate, s.unchanged = true, bytes.Equal(body, existing)
	}
	s.seen[page.Page] = body
	if len(s.seen) == 1 {
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"status":"page_stored","missing_pages":[2]}`)
		return
	}
	_, _ = io.WriteString(w, `{"status":"apply"}`)
}

func writeInventoryFixtureDisabled(w http.ResponseWriter) {
	w.WriteHeader(http.StatusForbidden)
	_, _ = io.WriteString(w, `{"status":"inventory_disabled"}`)
}

func provisionInventoryFixture(t *testing.T) (*securityinventorystate.Store, string, securityinventory.Binding) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "inventory.db")
	binding := securityinventory.Binding{Scope: securityinventory.Scope{ClientID: 3, AgentID: 7, AssetID: 9},
		Source: "dpkg", Instance: "host", Generation: 2}
	store, err := securityinventorystate.Create(file, binding)
	if err != nil {
		t.Fatal(err)
	}
	return store, file, binding
}

func inventoryCaptureFixture() securityinventory.Capture {
	capture := securityinventory.Capture{Surface: securityinventory.Surface{Source: "dpkg", Instance: "host",
		OS: "linux", OSRelease: "13", Architecture: "amd64"}, CapturedAt: time.Now().UTC(), Coverage: "complete"}
	for index := 1; index <= securityinventory.MaxPageItems+1; index++ {
		capture.Items = append(capture.Items, inventoryFixtureItem(index))
	}
	return capture
}

func inventoryFixtureItem(index int) securityinventory.Item {
	return securityinventory.Item{InstallationID: fmt.Sprintf("%064x", index), Operation: "present", Ecosystem: "dpkg",
		NativeName: fmt.Sprintf("fixture-package-%d", index), NativeVersion: "7:2.4.1-1", Architecture: "amd64"}
}

func inventoryFixtureClient(server *httptest.Server, binding securityinventory.Binding, claim string) *SecurityInventoryClient {
	cfg := config.Config{APIBaseURL: server.URL, AgentID: int(binding.Scope.AgentID), AgentClientID: int(binding.Scope.ClientID),
		Agent: config.AgentCfg{Token: "fixture-inventory-auth"}}
	client := NewSecurityInventoryClient(cfg, claim)
	client.cl.Transport = server.Client().Transport
	return client
}
