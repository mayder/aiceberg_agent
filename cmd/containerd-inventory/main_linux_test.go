package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/you/aiceberg_agent/internal/common/config"
)

func TestConfiguredInventoryTasksRejectAmbiguousOrInvalidScopes(t *testing.T) {
	cfg := config.Config{ContainerContainerdNamespace: "moby"}
	t.Setenv("AICEBERG_CONTAINERD_INVENTORY_TASK", "")
	t.Setenv("AICEBERG_CONTAINERD_INVENTORY_ECOSYSTEM", "")
	const valid = `[{"task":"php","ecosystem":"dpkg"},{"task":"db","ecosystem":"rpm"}]`
	t.Setenv("AICEBERG_CONTAINERD_INVENTORY_TASKS", valid)
	handler, err := configuredInventoryHandler(cfg)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/inventory/containerd", nil))
	if response.Code != http.StatusForbidden {
		t.Fatalf("the generic surface was not denied: %d", response.Code)
	}
	for _, raw := range []string{
		`[]`, `null`, valid + ` []`, `[{"task":"php","ecosystem":"dpkg","path":"/tmp"}]`,
		`[{"task":"php","ecosystem":"dpkg"},{"task":"php","ecosystem":"dpkg"}]`,
		`[{"task":"php","ecosystem":"unknown"}]`,
	} {
		t.Setenv("AICEBERG_CONTAINERD_INVENTORY_TASKS", raw)
		if _, err := configuredInventoryHandler(cfg); err == nil {
			t.Fatal("invalid scope accepted")
		}
	}
	t.Setenv("AICEBERG_CONTAINERD_INVENTORY_TASKS", valid)
	t.Setenv("AICEBERG_CONTAINERD_INVENTORY_TASK", "legacy")
	if _, err := configuredInventoryHandler(cfg); err == nil {
		t.Fatal("both configuration modes were accepted")
	}
}
