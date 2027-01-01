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
