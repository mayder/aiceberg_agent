package agentless

import (
	"github.com/you/aiceberg_agent/internal/domain/entities"
	"github.com/you/aiceberg_agent/internal/platform/agentless/internal/probe"
)

var (
	icmpAdapter = regularProbe(runICMP, map[string]probe.Failure{"ping_fail": probe.Connection})
	tcpAdapter  = regularProbe(runTCP, map[string]probe.Failure{"connect_fail": probe.Connection}).
			withTarget(func(job entities.AgentlessJob) (string, int) { return endpointHost(job), endpointPort(job, 0) })
	dnsAdapter = regularProbe(runDNS, map[string]probe.Failure{"dns_fail": probe.Connection})
	tlsAdapter = regularProbe(runTLS, map[string]probe.Failure{
		"tls_fail": probe.Connection, "cert_expired": probe.Response,
	}).withTarget(func(job entities.AgentlessJob) (string, int) { return endpointHost(job), endpointPort(job, 443) })
	httpAdapter = regularProbe(runHTTP, map[string]probe.Failure{
		"invalid_url": probe.Configuration, "http_request": probe.Configuration,
		"http_fail": probe.Connection, "http_status": probe.Response,
	}).withTarget(httpProbeTarget)
)
