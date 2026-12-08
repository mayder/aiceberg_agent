package config

// ExtensionPreviewEnabled confines the experimental command to an opted-in
// HUB with a configured, tenant-bound agent identity.
func ExtensionPreviewEnabled(c Config) bool {
	return c.Mode() == "hub" && c.AgentID > 0 && c.AgentClientID > 0 && c.Agent.Token != "" &&
		boolEnv("AICEBERG_EXTENSION_PREVIEW_ENABLED", false)
}
