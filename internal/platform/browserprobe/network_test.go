package browserprobe

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"syscall"
	"testing"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
)

type blockedBrowserTransport struct {
	err error
}

func (transport blockedBrowserTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, transport.err
}

func TestBrowserDistinguishesHostPermissionDenialFromNetworkFailure(t *testing.T) {
	const origin = "http://127.0.0.1:9090"
	journey, err := validate(testRecipe(origin))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, operation, target string
		err                     error
		denied                  bool
	}{
		{"access denied", "dial", origin, syscall.EACCES, true},
		{"operation denied", "dial", origin, syscall.EPERM, true},
		{"connection refused", "dial", origin, syscall.ECONNREFUSED, false},
		{"different operation", "read", origin, syscall.EACCES, false},
		{"unapproved origin", "dial", "http://127.0.0.1:9091", syscall.EACCES, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			gate := requestGate{recipe: journey, client: &http.Client{Transport: blockedBrowserTransport{
				err: &net.OpError{Op: test.operation, Net: "tcp", Err: test.err},
			}}}
			event := &fetch.EventRequestPaused{Request: &network.Request{Method: http.MethodGet, URL: test.target}}
			if _, allowed := gate.response(t.Context(), event); allowed || gate.originPermissionDenied.Load() != test.denied {
				t.Fatalf("allowed=%t permission denied=%t", allowed, gate.originPermissionDenied.Load())
			}
		})
	}
}

func TestStaticBundleLimitPreservesTotalResponseBudget(t *testing.T) {
	payload := make([]byte, maxStaticBundle)
	event := &fetch.EventRequestPaused{
		Request: &network.Request{Method: http.MethodGet}, ResourceType: network.ResourceTypeStylesheet,
	}
	gate := &requestGate{}
	for range maxTotalBodies / maxStaticBundle {
		response := &http.Response{Body: io.NopCloser(bytes.NewReader(payload)), ContentLength: -1}
		if _, allowed := gate.readResponseBody(event, response); !allowed || gate.exceeded.Load() {
			t.Fatal("valid chunked stylesheet was blocked within the total budget")
		}
	}
	response := &http.Response{Body: io.NopCloser(bytes.NewReader(payload[:1])), ContentLength: 1}
	if _, allowed := gate.readResponseBody(event, response); allowed || !gate.exceeded.Load() {
		t.Fatal("stylesheet exceeded the shared budget")
	}
}
