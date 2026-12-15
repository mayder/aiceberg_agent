package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

type storageMetricsFixture struct{}

func (storageMetricsFixture) Name() string            { return "sysmetrics" }
func (storageMetricsFixture) Interval() time.Duration { return time.Minute }
func (storageMetricsFixture) Collect(context.Context) ([]byte, error) {
	return []byte(`{"storage_pressure":{"schema_version":1,"window_sec":35},"inventory":{"packages":[]}}`), nil
}

func TestMetricsCollectorKeepsStoragePressure(t *testing.T) {
	collector := newFilteredCollector(storageMetricsFixture{}, "sysmetrics", "/v1/metrics", time.Minute, metricsKeys())
	body, err := collector.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if want := `{"schema_version":1,"window_sec":35}`; string(payload["storage_pressure"]) != want {
		t.Fatalf("storage_pressure = %s, want %s", payload["storage_pressure"], want)
	}
	if _, exists := payload["inventory"]; exists {
		t.Fatal("inventory leaked into the periodic metrics payload")
	}
}
