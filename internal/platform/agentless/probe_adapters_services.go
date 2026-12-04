package agentless

import (
	"github.com/you/aiceberg_agent/internal/platform/agentless/internal/probe"
)

var (
	openmetricsAdapter = regularProbe(runOpenMetrics, exporterProbeFailures("openmetrics"))
	jolokiaAdapter     = regularProbe(runJolokia, exporterProbeFailures("jolokia"))
	postgresqlAdapter  = regularProbe(runPostgres, map[string]probe.Failure{
		"invalid_postgresql_config": probe.Configuration, "postgresql_credential_unavailable": probe.Configuration,
		"postgresql_access_denied": probe.Configuration, "postgresql_connection_failed": probe.Connection,
		"postgresql_read_failed": probe.Response, "postgresql_statement_timeout": probe.Deadline,
	})
	mysqlAdapter = regularProbe(runMySQL, map[string]probe.Failure{
		"invalid_mysql_config": probe.Configuration, "mysql_credential_unavailable": probe.Configuration,
		"mysql_access_denied": probe.Configuration, "mysql_connection_failed": probe.Connection,
		"mysql_auth_plugin_unsupported": probe.Configuration,
		"mysql_read_failed":             probe.Response, "invalid_mysql_response": probe.Response,
	})
	jmxAdapter = regularProbe(runJMXProbe, map[string]probe.Failure{
		"invalid_jmx_config": probe.Configuration, "jmx_invalid_profile": probe.Configuration,
		"jmx_worker_unavailable": probe.Configuration, "jmx_credential_unavailable": probe.Configuration,
		"jmx_access_denied": probe.Configuration, "jmx_endpoint_not_allowed": probe.Configuration,
		"jmx_tls_failed": probe.Configuration, "jmx_unavailable": probe.Connection,
		"jmx_response_rejected": probe.Response, "jmx_timeout": probe.Budget,
	})
)

func exporterProbeFailures(protocol string) map[string]probe.Failure {
	return map[string]probe.Failure{
		"invalid_" + protocol + "_config":   probe.Configuration,
		"invalid_" + protocol + "_response": probe.Response,
		httpCredentialUnavailable:           probe.Configuration,
		httpAccessDenied:                    probe.Configuration,
		"http_fail":                         probe.Connection,
		"http_status":                       probe.Response,
	}
}
