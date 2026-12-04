package agentless

import (
	"github.com/you/aiceberg_agent/internal/platform/agentless/internal/probe"
)

var (
	ipmiAdapter = regularProbe(runIPMI, map[string]probe.Failure{
		"invalid_ipmi_config": probe.Configuration, "ipmi_credential_unavailable": probe.Configuration,
		"ipmi_tool_unavailable": probe.Configuration, "ipmi_read_failed": probe.Response,
		"invalid_ipmi_response": probe.Response,
	})
	vcenterAdapter = regularProbe(runVCenter, map[string]probe.Failure{
		"invalid_vcenter_config": probe.Configuration, "vcenter_credential_unavailable": probe.Configuration,
		"vcenter_access_denied": probe.Configuration, "vcenter_scope_mismatch": probe.Configuration,
		"vcenter_connection_failed": probe.Connection, "invalid_vcenter_response": probe.Response,
		"vcenter_query_timeout": probe.Budget,
	})
	sshAdapter = regularProbe(runSSHProbe, map[string]probe.Failure{
		"invalid_ssh_config": probe.Configuration, "ssh_credential_unavailable": probe.Configuration,
		"ssh_host_key_mismatch": probe.Configuration, "ssh_access_denied": probe.Configuration,
		"ssh_connection_failed": probe.Connection,
		"ssh_read_failed":       probe.Response, "invalid_ssh_response": probe.Response,
	})
	telnetAdapter = regularProbe(runTelnetProbe, map[string]probe.Failure{
		"invalid_telnet_config": probe.Configuration, "telnet_target_not_allowed": probe.Configuration,
		"telnet_worker_failed": probe.Configuration, "telnet_connection_failed": probe.Connection,
		"telnet_unrecognized_protocol": probe.Response, "telnet_response_limit": probe.Response,
		"telnet_read_failed": probe.Response,
	})
	browserAdapter = regularProbe(runBrowserProbe, map[string]probe.Failure{
		"invalid_browser_config": probe.Configuration, "browser_invalid_recipe": probe.Configuration,
		"browser_not_allowed": probe.Configuration, "browser_runner_unavailable": probe.Configuration,
		"browser_busy": probe.Configuration, "browser_step_failed": probe.Response,
		"browser_resource_limit": probe.Response, "browser_cancelled": probe.Cancelled,
		"browser_timeout": probe.Budget,
	})
	discoveryAdapter = regularProbe(runDiscoveryAssisted, map[string]probe.Failure{
		"discovery_policy_invalid": probe.Configuration, "discovery_canceled": probe.Cancelled,
	})
)
