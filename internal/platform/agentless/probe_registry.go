package agentless

import (
	"context"

	"github.com/you/aiceberg_agent/internal/domain/entities"
	"github.com/you/aiceberg_agent/internal/platform/agentless/internal/probe"
)

// Protocol-specific stages stay with the adapter. The dispatcher supplies
// shared handling for cancellation, scope and the enclosing context budget.
var probeAdapters = map[string]probeAdapter{
	"icmp":        icmpAdapter,
	"tcp":         tcpAdapter,
	"dns":         dnsAdapter,
	"tls":         tlsAdapter,
	"http":        httpAdapter,
	"openmetrics": openmetricsAdapter,
	"jolokia":     jolokiaAdapter,
	"postgresql":  postgresqlAdapter,
	"mysql":       mysqlAdapter,
	"jmx":         jmxAdapter,
	"ipmi":        ipmiAdapter,
	"vcenter":     vcenterAdapter,
	"ssh":         sshAdapter,
	"telnet":      telnetAdapter,
	"browser":     browserAdapter,
	"discovery":   discoveryAdapter,
	"snmp":        snmpAdapter,
}

func (adapter probeAdapter) withTarget(target probeTarget) probeAdapter {
	adapter.target = target
	return adapter
}

func regularProbe(run func(context.Context, entities.AgentlessJob) Result, failures map[string]probe.Failure) probeAdapter {
	return probeAdapter{
		collect: func(ctx context.Context, job entities.AgentlessJob, _ probeSegmentSink) Result {
			return run(ctx, job)
		},
		failures: failures,
	}
}
