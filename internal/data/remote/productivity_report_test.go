package remote

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
)

const syntheticProductivity = `{"envelope_id":"sample-10","metrics":{"cpu_percent":0},"observed_at":"2026-09-22T15:05:00Z","session":{"state":"idle"}}`
const syntheticStored = `{"status":"ok","agente_id":10,"cliente_id":7,"stored":true,"envelope_id":"sample-10","status_uso":"idle"}`

func productivityFixture(t *testing.T, handler http.HandlerFunc) (*ProductivityClient, ProductivitySample) {
	t.Helper()
	upstream := httptest.NewTLSServer(handler)
	t.Cleanup(upstream.Close)
	cfg := config.Config{APIBaseURL: upstream.URL, AgentMode: "direct", AgentClientID: 7, AgentID: 10,
		Agent: config.AgentCfg{Token: "synthetic-only"}}
	client := NewProductivityClient(cfg)
	client.cl.Transport = upstream.Client().Transport
	sample := ProductivitySample{EnvelopeID: "sample-10", ObservedAt: time.Date(2026, 9, 22, 12, 5, 0, 0,
		time.FixedZone("UTC-3", -3*3600)), Usage: "idle"}
	return client, sample
}

func TestProductivityExplicitDelivery(t *testing.T) {
	var calls atomic.Int32
	client, sample := productivityFixture(t, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || r.URL.RequestURI() != "/v1/agent/productivity-report" ||
			r.Header.Get("Authorization") != "Token synthetic-only" || r.Header.Get("X-Agent-Identity") == "" ||
			r.Header.Get("Content-Type") != "application/json" || string(raw) != syntheticProductivity {
			t.Error("unexpected envelope, route or identity")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		calls.Add(1)
		_, _ = io.WriteString(w, syntheticStored)
	})
	for _, mode := range []string{"direct", "hub"} {
		client.cfg.AgentMode = mode
		if stored, err := client.Send(context.Background(), sample); err != nil || !stored {
			t.Fatal(mode, stored, err)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("expected only explicit deliveries")
	}
}

func TestProductivityRefusesAmbiguousReceipts(t *testing.T) {
	const disabled = `{"status":"ok","agente_id":10,"cliente_id":7,"stored":false,"reason":"feature_disabled"}`
	for _, receipt := range []string{
		disabled, "{}", syntheticStored + "{}", strings.Replace(syntheticStored, "sample-10", "other", 1),
		strings.Replace(syntheticStored, "7", "8", 1), strings.Replace(syntheticStored, ":10", ":11", 1),
		strings.Replace(disabled, "feature_disabled", "schema_unavailable", 1), strings.Repeat(" ", 4096) + syntheticStored,
	} {
		client, sample := productivityFixture(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, receipt)
		})
		if stored, err := client.Send(context.Background(), sample); stored || (err == nil) != (receipt == disabled) {
			t.Fatal("unexpected receipt result", stored, err)
		}
	}
}

func TestProductivityRefusesUnsafeDelivery(t *testing.T) {
	client, sample := productivityFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("unexpected request")
	})
	for _, invalid := range []ProductivitySample{
		{}, {EnvelopeID: "unknown id", ObservedAt: sample.ObservedAt, Usage: "idle"},
		{EnvelopeID: "x", ObservedAt: sample.ObservedAt, Usage: "unknown"},
		{EnvelopeID: "x", ObservedAt: sample.ObservedAt, Usage: "active", CPUPercent: math.NaN()},
		{EnvelopeID: "x", ObservedAt: sample.ObservedAt, Usage: "idle", CPUPercent: 101},
	} {
		if stored, err := client.Send(context.Background(), invalid); stored || err == nil {
			t.Fatal("invalid sample accepted")
		}
	}
	base := client.cfg
	for _, disable := range []func(*config.Config){
		func(c *config.Config) { c.AgentMode = "relay" },
		func(c *config.Config) { c.TLSInsecureSkip = true },
		func(c *config.Config) { c.Agent.Token = "" },
		func(c *config.Config) { c.AgentClientID = 0 },
		func(c *config.Config) { c.AgentID = 0 },
		func(c *config.Config) { c.APIBaseURL = strings.Replace(c.APIBaseURL, "https:", "http:", 1) },
	} {
		client.cfg = base
		disable(&client.cfg)
		if stored, err := client.Send(context.Background(), sample); stored || err == nil {
			t.Fatal("invalid transport accepted")
		}
	}
}

func TestProductivityBlocksRedirect(t *testing.T) {
	client, sample := productivityFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != productivityPath {
			t.Error("followed redirect")
		}
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	})
	if stored, err := client.Send(context.Background(), sample); stored || err == nil {
		t.Fatal("accepted redirect")
	}
}
