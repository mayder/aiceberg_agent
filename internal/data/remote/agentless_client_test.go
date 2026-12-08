package remote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/entities"
)

func TestAgentlessHubClientFetchJobsWithCommandOptions(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/hub-agentless/jobs" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Token test-token" {
			t.Fatalf("unexpected auth header: %q", got)
		}
		if got := r.Header.Get("X-Agent-Identity"); got == "" {
			t.Fatalf("expected identity header")
		}
		got = r.URL.Query()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "ok",
			"count":  1,
			"jobs": []map[string]any{
				{
					"check_id":       101,
					"ativo_id":       22,
					"cliente_id":     33,
					"tipo":           "snmp",
					"command_id":     "cmd-agentless",
					"correlation_id": "corr-agentless",
				},
			},
		})
	}))
	defer srv.Close()

	client := NewAgentlessHubClient(agentlessIdentityTestConfig(srv.URL))
	jobs, err := client.FetchJobsWithOptions(context.Background(), 25, true, 90, AgentlessFetchOptions{
		CommandID:     " cmd-agentless ",
		CorrelationID: " corr-agentless ",
		CheckIDs:      []int{101, 0, 202},
	})
	if err != nil {
		t.Fatalf("fetch jobs: %v", err)
	}
	if got.Get("limit") != "25" || got.Get("lock") != "1" || got.Get("lock_sec") != "90" {
		t.Fatalf("query base inesperada: %#v", got)
	}
	if got.Get("command_id") != "cmd-agentless" || got.Get("correlation_id") != "corr-agentless" {
		t.Fatalf("refs operacionais ausentes: %#v", got)
	}
	if got.Get("check_ids") != "101,202" {
		t.Fatalf("check_ids inesperado: %#v", got)
	}
	if len(jobs) != 1 || jobs[0].CommandID != "cmd-agentless" || jobs[0].CorrelationID != "corr-agentless" {
		t.Fatalf("jobs decodificados sem refs: %#v", jobs)
	}
}

func TestAgentlessHubClientOnlyRequestsStrictDueTimeForOptedInRoutine(t *testing.T) {
	tests := []struct {
		name     string
		strict   bool
		options  AgentlessFetchOptions
		expected string
	}{
		{name: "legacy routine"},
		{name: "strict routine", strict: true, expected: "0"},
		{name: "manual command", strict: true, options: AgentlessFetchOptions{CommandID: "manual", CheckIDs: []int{5}}},
		{name: "explicit checks", strict: true, options: AgentlessFetchOptions{CheckIDs: []int{5}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			query := make(chan url.Values, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query <- r.URL.Query()
				_, _ = w.Write([]byte(`{"status":"ok","count":0,"jobs":[]}`))
			}))
			defer server.Close()
			cfg := agentlessIdentityTestConfig(server.URL)
			cfg.AgentlessRespectDueAt = test.strict
			client := NewAgentlessHubClient(cfg)
			if _, err := client.FetchJobsWithOptions(context.Background(), 5, true, 60, test.options); err != nil {
				t.Fatal(err)
			}
			if got := (<-query).Get("due_grace_sec"); got != test.expected {
				t.Fatalf("due_grace_sec = %q, want %q", got, test.expected)
			}
		})
	}
}

func TestAgentlessHubClientReportsSafeBlockForTheRequestedCommand(t *testing.T) {
	for _, tc := range []struct {
		name, requested, correlation, code, expected string
		checkID                                      int
	}{
		{"known reason", "cmd", "corr", "diagnostic_probe_not_dispatchable", "diagnostic_probe_not_dispatchable", 17},
		{"redacts unknown reason", "cmd", "corr", "private server detail", "agentless_job_blocked", 17},
		{"different check", "cmd", "corr", "snmp_binding_scope_invalid", "", 18},
		{"different correlation", "cmd", "another", "snmp_binding_scope_invalid", "", 17},
		{"routine pull", "", "corr", "snmp_binding_scope_invalid", "", 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "ok", "correlation_id": tc.correlation,
					"blocked_checks": []agentlessBlockedCheck{{CheckID: tc.checkID, Code: tc.code}},
				})
			}))
			defer srv.Close()
			client := NewAgentlessHubClient(agentlessIdentityTestConfig(srv.URL))
			_, err := client.FetchJobsWithOptions(context.Background(), 1, true, 60, AgentlessFetchOptions{
				CommandID: tc.requested, CorrelationID: "corr", CheckIDs: []int{17},
			})
			if tc.expected == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var blocked *AgentlessCommandBlockedError
			if !errors.As(err, &blocked) || blocked.Error() != tc.expected {
				t.Fatalf("unexpected block: %v", err)
			}
		})
	}
}

func TestAgentlessHubClientSendObservationsIncludesSegmentMeta(t *testing.T) {
	t.Helper()

	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/hub-agentless/observations" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Token test-token" {
			t.Fatalf("unexpected auth header: %q", got)
		}
		if got := r.Header.Get("X-Agent-Identity"); got == "" {
			t.Fatalf("expected identity header")
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "saved": 1})
	}))
	defer srv.Close()

	started := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)
	client := NewAgentlessHubClient(agentlessIdentityTestConfig(srv.URL))
	err := client.SendObservations(context.Background(), []entities.AgentlessObservation{
		{
			CheckID:          77,
			Status:           "ok",
			Payload:          map[string]any{"stats": map[string]any{}},
			ObservedAt:       started,
			CollectionKind:   "switchport_slow",
			CommandID:        "cmd-pkg36",
			CorrelationID:    "corr-pkg36",
			SegmentID:        "switchport_slow",
			SegmentSeq:       2,
			IsPartial:        true,
			IsFinal:          false,
			SegmentStartedAt: &started,
		},
	})
	if err != nil {
		t.Fatalf("send observations: %v", err)
	}

	items, ok := got["observations"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("observations inesperado: %#v", got["observations"])
	}
	item, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("observation invalida: %#v", items[0])
	}
	if item["collection_kind"] != "switchport_slow" || item["snmp_collection_kind"] != "switchport_slow" {
		t.Fatalf("collection_kind ausente: %#v", item)
	}
	if item["command_id"] != "cmd-pkg36" || item["correlation_id"] != "corr-pkg36" {
		t.Fatalf("refs operacionais ausentes: %#v", item)
	}
	if item["segment_id"] != "switchport_slow" {
		t.Fatalf("segment_id ausente: %#v", item)
	}
	if item["segment_seq"] != float64(2) {
		t.Fatalf("segment_seq inesperado: %#v", item["segment_seq"])
	}
	if item["is_partial"] != true || item["is_final"] != false {
		t.Fatalf("flags parciais inesperadas: %#v", item)
	}
	if item["segment_started_at"] != "2026-04-10 12:00:00" {
		t.Fatalf("segment_started_at inesperado: %#v", item["segment_started_at"])
	}
}

func agentlessIdentityTestConfig(apiBaseURL string) config.Config {
	return config.Config{
		APIBaseURL:    apiBaseURL,
		Agent:         config.AgentCfg{Token: "test-token"},
		AgentClientID: 7,
		AgentID:       42,
	}
}

func TestAgentlessHubClientUsesStableObservationKeyOnRetry(t *testing.T) {
	keys := make(chan []string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Observations []struct {
				Key string `json:"dedupe_key"`
			} `json:"observations"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Observations) != 3 {
			t.Errorf("invalid delivery: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		keys <- []string{body.Observations[0].Key, body.Observations[1].Key, body.Observations[2].Key}
		_, _ = w.Write([]byte(`{"status":"ok","saved":3}`))
	}))
	defer server.Close()
	client := NewAgentlessHubClient(agentlessIdentityTestConfig(server.URL))
	batch := []entities.AgentlessObservation{
		{ID: "fixture-one", CheckID: 77, Status: "ok"},
		{ID: "fixture-two", CheckID: 77, Status: "ok"},
		{ID: "fixture-three", CheckID: 77, Status: "ok", DedupeKey: "existing-segment-key"},
	}
	for range 2 {
		if err := client.SendObservations(context.Background(), batch); err != nil {
			t.Fatal(err)
		}
	}
	first, second := <-keys, <-keys
	if !strings.HasPrefix(first[0], "check:77|observation:") || !strings.HasPrefix(first[1], "check:77|observation:") ||
		first[0] == first[1] || first[2] != "existing-segment-key" {
		t.Fatalf("unexpected delivery keys: %v", first)
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatal("retry changed an observation identity")
		}
	}
}

func TestAgentlessHubClientSendObservationsSerializaPerfilProprietario(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/hub-agentless/observations" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "saved": 1})
	}))
	defer srv.Close()

	client := NewAgentlessHubClient(config.Config{APIBaseURL: srv.URL})
	err := client.SendObservations(context.Background(), []entities.AgentlessObservation{
		{
			CheckID: 77,
			Status:  "ok",
			Payload: map[string]any{
				"vendor_profile_applied": true,
				"profile_key":            "ale_oaw_ap_base_v1",
				"profile_version":        "1.0.0",
				"cpu_percent":            12,
				"memory_percent":         64,
				"cpu_memory": map[string]any{
					"source_profile": "ale_oaw_ap_base_v1",
					"vendor_samples": []map[string]any{
						{
							"name":          "ap_cpu_utilization",
							"oid":           "1.3.6.1.4.1.6486.1.1.0",
							"canonical_key": "cpu_percent",
							"source_mib":    "OAW-APxxxx",
							"value":         12,
						},
					},
				},
				"oids_success": []map[string]any{
					{"oid": "1.3.6.1.4.1.6486.1.1.0", "name": "ok_oid", "value": 12},
				},
				"oids_failed": []map[string]any{
					{"oid": "1.3.6.1.4.1.6486.1.2.0", "name": "fail_oid", "error": "sem retorno"},
				},
				"fallback_used": true,
			},
			ObservedAt: time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC),
		},
	})
	if err != nil {
		t.Fatalf("send observations: %v", err)
	}

	items, ok := got["observations"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("observations inesperado: %#v", got["observations"])
	}
	item, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("observation invalida: %#v", items[0])
	}
	payload, ok := item["payload_json"].(map[string]any)
	if !ok {
		t.Fatalf("payload_json inesperado: %#v", item["payload_json"])
	}
	if payload["vendor_profile_applied"] != true || payload["profile_key"] != "ale_oaw_ap_base_v1" || payload["profile_version"] != "1.0.0" || payload["fallback_used"] != true {
		t.Fatalf("metadados do perfil nao serializados: %#v", payload)
	}
	if payload["cpu_percent"] != float64(12) || payload["memory_percent"] != float64(64) {
		t.Fatalf("cpu/mem canonicos nao serializados: %#v", payload)
	}
	cpuMemory, ok := payload["cpu_memory"].(map[string]any)
	if !ok || cpuMemory["source_profile"] != "ale_oaw_ap_base_v1" {
		t.Fatalf("cpu_memory nao serializado: %#v", payload["cpu_memory"])
	}
	samples, ok := cpuMemory["vendor_samples"].([]any)
	if !ok || len(samples) != 1 {
		t.Fatalf("vendor_samples nao serializado: %#v", cpuMemory["vendor_samples"])
	}
	if success, ok := payload["oids_success"].([]any); !ok || len(success) != 1 {
		t.Fatalf("oids_success nao serializado: %#v", payload["oids_success"])
	}
	if failed, ok := payload["oids_failed"].([]any); !ok || len(failed) != 1 {
		t.Fatalf("oids_failed nao serializado: %#v", payload["oids_failed"])
	}
}
