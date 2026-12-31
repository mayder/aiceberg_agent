package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/entities"
)

func TestAgentlessAttemptTimingIsExplicitUTCWithoutMutatingObservation(t *testing.T) {
	var attempts []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Observations []map[string]any `json:"observations"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		attempts = append(attempts, body.Observations...)
		fmt.Fprint(w, `{"status":"ok","saved":3,"failed":0}`)
	}))
	defer server.Close()
	at := time.Date(2026, 11, 6, 9, 0, 0, 123456789, time.FixedZone("local", -3*3600))
	o := entities.AgentlessObservation{ID: "persisted", CheckID: 7, ObservedAt: at, SegmentStartedAt: &at, DedupeKey: "immutable", Payload: map[string]any{"original": true}}
	client := NewAgentlessHubClient(config.Config{APIBaseURL: server.URL})
	started := at.Add(-time.Second)
	probe := entities.AgentlessObservation{ID: "probe", CheckID: 8, CollectionStartedAt: &started, ObservedAt: at}
	legacy := entities.AgentlessObservation{ID: "old", CheckID: 9, ObservedAt: at}
	for i := 0; i < 2; i++ {
		if err := client.SendObservations(context.Background(), []entities.AgentlessObservation{o, probe, legacy}); err != nil {
			t.Fatal(err)
		}
	}
	if len(attempts) != 6 {
		t.Fatalf("got %d observations", len(attempts))
	}
	for i, item := range attempts {
		timing := item["delivery_timing"].(map[string]any)
		if timing["version"] != "agentless_delivery_v1" || timing["segment_finished_at"] != "2026-11-06T12:00:00.123456789Z" {
			t.Fatalf("wrong origin: %v", timing)
		}
		if _, err := time.Parse(time.RFC3339Nano, timing["hub_send_started_at"].(string)); err != nil {
			t.Fatal(err)
		}
		if i%3 == 2 {
			if _, exists := timing["collection_started_at"]; exists {
				t.Fatal("legacy observation received a fabricated start")
			}
			continue
		}
		if i%3 == 1 {
			if timing["collection_started_at"] != started.UTC().Format(time.RFC3339Nano) || item["segment_started_at"] != nil {
				t.Fatal("probe lost its start or changed segment identity")
			}
			continue
		}
		if timing["collection_started_at"] != at.UTC().Format(time.RFC3339Nano) || item["dedupe_key"] != "immutable" {
			t.Fatal("dedupe changed")
		}
	}
	if len(o.Payload) != 1 || o.ID != "persisted" || !o.ObservedAt.Equal(at) {
		t.Fatal("mutated queued observation")
	}
	if attempts[0]["delivery_timing"].(map[string]any)["hub_send_started_at"] == attempts[3]["delivery_timing"].(map[string]any)["hub_send_started_at"] {
		t.Fatal("retry reused attempt time")
	}
}

func TestAgentlessDeliveryTransportErrorDoesNotExposeURL(t *testing.T) {
	const private = "fixture-private-endpoint"
	client := NewAgentlessHubClient(config.Config{APIBaseURL: "https://example.invalid/" + private})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := client.SendObservations(ctx, []entities.AgentlessObservation{{CheckID: 1}})
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), private) {
		t.Fatal("delivery leaked the API URL or lost the cancellation cause")
	}
}

func TestAgentlessPartialServiceOrUnclassifiedFailureNeverIsolates(t *testing.T) {
	for _, class := range []string{"service", "", "payload"} {
		t.Run(class, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"status":"ok","saved":0,"failed":1,"failure_class":%q}`, class)
			}))
			defer server.Close()
			client := NewAgentlessHubClient(config.Config{APIBaseURL: server.URL})
			err := client.SendObservations(context.Background(), []entities.AgentlessObservation{{CheckID: 7, DedupeKey: "stable"}})
			delivery, ok := err.(*AgentlessDeliveryError)
			if !ok || delivery.PayloadRejected != (class == "payload") {
				t.Fatalf("incorrect retry classification: %v", err)
			}
		})
	}
}
