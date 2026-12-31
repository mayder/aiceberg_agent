package agentless

import (
	"math"
	"net/http"
	"time"
)

// Use the first origin even if the final HTTP response came from a CDN.
// A verified leaf is the only source for the legacy certificate-day signal.
func addHTTPSExpiry(payload map[string]any, resp *http.Response, at time.Time) {
	for resp.Request != nil && resp.Request.Response != nil {
		resp = resp.Request.Response
	}
	if resp.TLS == nil || len(resp.TLS.VerifiedChains)==0 || len(resp.TLS.VerifiedChains[0])==0 {
		return
	}
	leaf := resp.TLS.VerifiedChains[0][0]
	payload["days_to_expire"] = int(math.Floor(leaf.NotAfter.Sub(at).Hours() / 24))
}
