package agentless

import (
	"context"

	"github.com/you/aiceberg_agent/internal/domain/entities"
	"github.com/you/aiceberg_agent/internal/platform/agentless/internal/probe"
)

var (
	snmpAdapter = probeAdapter{
		collect:       collectSNMPProbe,
		flushPartials: shouldFlushSNMPPartials,
		cost:          snmpObservationCost,
		failures: map[string]probe.Failure{
			"snmp_no_profile": probe.Configuration, "snmp_auth": probe.Configuration,
			"snmp_refused": probe.Connection, "snmp_timeout": probe.Deadline,
			"snmp_time_budget_exceeded": probe.Budget, "snmp_cancelled": probe.Cancelled,
			"snmp_canceled": probe.Cancelled, "snmp_unsupported_version": probe.UnsupportedVersion,
		},
	}
)

func collectSNMPProbe(ctx context.Context, job entities.AgentlessJob, sink probeSegmentSink) Result {
	if sink == nil {
		return runSNMP(ctx, job)
	}
	return runSNMPWithPartials(ctx, job, func(partial snmpPartialResult) {
		sink(probeSegment(partial))
	})
}

func snmpObservationCost(job entities.AgentlessJob) int {
	if job.SNMP == nil ||
		job.Config["snmp_basic_probe"] == true || !shouldFlushSNMPPartials(job) || endpointHost(job) == "" {
		return 1
	}
	plan := buildSNMPPlan(job, "")
	cost := 1
	for _, name := range plan.Groups {
		if _, supported := snmpGroupDefs[name]; supported {
			cost++
		}
	}
	if len(plan.CustomGet)+len(plan.CustomWalk) > 0 {
		cost++
	}
	return cost
}
