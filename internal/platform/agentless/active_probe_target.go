package agentless

import (
	"net/url"
	"strconv"

	"github.com/you/aiceberg_agent/internal/domain/entities"
)

// ActiveProbeTarget exposes the effective destination when the adapter
// resolves it differently from the HUB admission defaults.
func ActiveProbeTarget(job entities.AgentlessJob) (host string, port int, handled bool) {
	target := probeAdapters[probeProtocol(job.Tipo)].target
	if target == nil {
		return "", 0, false
	}
	host, port = target(job)
	return host, port, true
}

func httpProbeTarget(job entities.AgentlessJob) (string, int) {
	raw, err := buildHTTPURL(job)
	if err != nil {
		return "", 0
	}
	target, err := url.Parse(raw)
	if err != nil || target.Hostname() == "" {
		return "", 0
	}
	if explicit := target.Port(); explicit != "" {
		port, _ := strconv.Atoi(explicit)
		return target.Hostname(), port
	}
	switch target.Scheme {
	case "http":
		return target.Hostname(), 80
	case "https":
		return target.Hostname(), 443
	default:
		return target.Hostname(), 0
	}
}
