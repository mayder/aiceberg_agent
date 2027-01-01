package agentless

import (
	"net/http"
	"net/http/httptrace"
	"sync"
	"time"
)

// The receipt uses one monotonic clock. Never retain hosts, addresses, headers
// or connections from the transport callbacks, which may run concurrently.
type httpsTiming struct {
	mu                            sync.Mutex
	connected, written, firstByte time.Time
	reused, ambiguous             bool
}

func (m *httpsTiming) trace(req *http.Request) *http.Request {
	trace := &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.mark(&m.connected)
			m.reused = info.Reused
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.mark(&m.written)
			if info.Err != nil {
				m.ambiguous = true
			}
		},
		GotFirstResponseByte: func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.mark(&m.firstByte)
		},
	}
	return req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
}

func (m *httpsTiming) mark(at *time.Time) {
	if !at.IsZero() {
		m.ambiguous = true
	}
	*at = time.Now()
}

func (m *httpsTiming) record(payload map[string]any, resp *http.Response, start, end time.Time) {
	if resp.Request == nil || resp.Request.Response != nil || resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ambiguous || m.connected.Before(start) || m.written.Before(m.connected) || m.firstByte.Before(m.written) || end.Before(m.firstByte) {
		return
	}
	payload["https_timing_v1"] = map[string]any{
		"reused":     m.reused,
		"acquire_us": m.connected.Sub(start).Microseconds(),
		"write_us":   m.written.Sub(m.connected).Microseconds(),
		"wait_us":    m.firstByte.Sub(m.written).Microseconds(),
		"headers_us": end.Sub(m.firstByte).Microseconds(),
	}
}
