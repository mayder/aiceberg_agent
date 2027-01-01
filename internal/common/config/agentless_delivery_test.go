package config

import "testing"

func TestLoadAgentlessDeliveryPriorityDefaultsOffAndExplicitOptIn(t *testing.T) {
	t.Setenv("AGENT_TOKEN", "fixture-token")
	t.Setenv("AGENT_ENV_FILE", "")
	t.Setenv("AGENTLESS_DELIVERY_PRIORITY", "")
	t.Setenv("AGENTLESS_FLUSH_DURING_POLL", "")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AgentlessDeliveryPriority || cfg.AgentlessFlushDuringPoll {
		t.Fatal("priority must require opt-in")
	}
	t.Setenv("AGENTLESS_DELIVERY_PRIORITY", "true")
	t.Setenv("AGENTLESS_FLUSH_DURING_POLL", "true")
	cfg, err = Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AgentlessDeliveryPriority || !cfg.AgentlessFlushDuringPoll {
		t.Fatal("priority opt-in ignored")
	}
	t.Setenv("AGENTLESS_DELIVERY_PRIORITY", "false")
	t.Setenv("AGENTLESS_FLUSH_DURING_POLL", "false")
	cfg, err = Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AgentlessDeliveryPriority || cfg.AgentlessFlushDuringPoll {
		t.Fatal("rollback ignored")
	}
}

func TestLoadAgentlessRoutineWorkers(t *testing.T) {
	t.Setenv("AGENT_TOKEN", "fixture-token")
	t.Setenv("AGENT_ENV_FILE", "")
	for raw, want := range map[string]int{"": 0, "invalid": 0, "12": 12, "16": 16} {
		t.Setenv("AGENTLESS_ROUTINE_WORKERS", raw)
		cfg, err := Load("")
		if err != nil || cfg.AgentlessRoutineWorkers != want {
			t.Fatalf("raw=%q workers=%d error=%v", raw, cfg.AgentlessRoutineWorkers, err)
		}
	}
}
