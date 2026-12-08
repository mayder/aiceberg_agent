package remote

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/monitoring"
)

func TestExtensionPreviewClientUsesFixedVerifiedEndpoint(t *testing.T) {
	t.Setenv("AICEBERG_EXTENSION_PREVIEW_ENABLED", "true")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != monitoring.ExtensionPreviewAPIPath || r.Method != http.MethodPost ||
			r.Header.Get("Authorization") != "Token fixture-extension-token" {
			t.Error("request did not use the authenticated preview route")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var request map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		if string(request["command_id"]) != `"extension-preview-1"` || len(request["ticket"]) != 66 {
			t.Error("wire command or ticket invalid")
		}
		switch string(request["action"]) {
		case `"claim"`:
			_, _ = w.Write([]byte(`{"contract":"monitoring.extension-preview.v1","command_id":"extension-preview-1"}`))
		case `"result"`:
			_, _ = w.Write([]byte(`{"contract":"monitoring.extension-preview.v1","command_id":"extension-preview-1","accepted":true}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	cfg := extensionPreviewTransportConfig(server.URL)
	client := NewExtensionPreviewClient(cfg)
	if client == nil {
		t.Fatal("qualified client did not register")
	}
	client.client.Transport = server.Client().Transport
	ticket := monitoring.ExtensionPreviewTicket{CommandID: "extension-preview-1", Ticket: strings.Repeat("a", 64)}
	if claim, ok, err := client.Claim(context.Background(), ticket); err != nil || !ok ||
		claim.CommandID != ticket.CommandID {
		t.Fatalf("valid claim exchange failed: %v", err)
	}
	if err := client.Report(context.Background(), monitoring.ExtensionPreviewResult{
		Contract: monitoring.ExtensionPreviewContract, CommandID: ticket.CommandID, Ticket: ticket.Ticket, Status: "rejected",
	}); err != nil {
		t.Fatal(err)
	}
	cfg.TLSInsecureSkip = true
	if NewExtensionPreviewClient(cfg) != nil {
		t.Fatal("unverified TLS was permitted")
	}
	t.Setenv("AICEBERG_EXTENSION_PREVIEW_ENABLED", "false")
	if NewExtensionPreviewClient(extensionPreviewTransportConfig(server.URL)) != nil {
		t.Fatal("disabled preview client was created")
	}
}

func TestExtensionPreviewClientRejectsRedirectAndOversizedReply(t *testing.T) {
	t.Setenv("AICEBERG_EXTENSION_PREVIEW_ENABLED", "true")
	for _, kind := range []string{"redirect", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != monitoring.ExtensionPreviewAPIPath {
					t.Error("preview request followed a redirect")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if kind == "redirect" {
					http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
					return
				}
				_, _ = w.Write([]byte(strings.Repeat(" ", monitoring.MaxExtensionPreviewClaim+1)))
			}))
			defer server.Close()
			client := NewExtensionPreviewClient(extensionPreviewTransportConfig(server.URL))
			client.client.Transport = server.Client().Transport
			ticket := monitoring.ExtensionPreviewTicket{CommandID: "extension-preview-1", Ticket: strings.Repeat("a", 64)}
			if _, ok, err := client.Claim(context.Background(), ticket); ok || err == nil {
				t.Fatal("invalid response accepted")
			}
		})
	}
}

func extensionPreviewTransportConfig(url string) config.Config {
	return config.Config{
		APIBaseURL: url, AgentMode: "hub", AgentID: 70, AgentClientID: 3,
		Agent: config.AgentCfg{Token: "fixture-extension-token"},
	}
}
