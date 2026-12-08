package remote

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/channel"
	"github.com/you/aiceberg_agent/internal/domain/monitoring"
	"github.com/you/aiceberg_agent/internal/platform/extensionprobe"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == extensionprobe.WorkerArgument {
		os.Exit(extensionprobe.Serve(context.Background(), os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

func TestExtensionPreviewRuntimeChannelFixture(t *testing.T) {
	if os.Getenv("AICEBERG_TEST_EXTENSION_RUNTIME_CHANNEL") == "" {
		t.Skip("isolated Runtime channel fixture required")
	}
	endpoint := os.Getenv("AICEBERG_TEST_EXTENSION_RUNTIME_URL")
	base, err := url.Parse(endpoint)
	if err != nil || base.Scheme != "https" || base.Hostname() != "127.0.0.1" ||
		base.User != nil || base.Path != "" || base.RawQuery != "" || base.Fragment != "" {
		t.Fatal("fixture must use a loopback HTTPS origin")
	}
	var envelope channel.Envelope
	if err := json.NewDecoder(os.Stdin).Decode(&envelope); err != nil {
		t.Fatal("missing Runtime command envelope")
	}
	nonce, _ := envelope.Payload["ticket"].(string)
	ticket := monitoring.ExtensionPreviewTicket{CommandID: envelope.CommandID, Ticket: nonce}
	if envelope.AgentID != "70" || envelope.Mode != channel.ModeHub || envelope.Payload["code"] != channel.CommandPreviewExtension ||
		len(envelope.Payload) != 2 || !ticket.Valid() {
		t.Fatal("incorrect Runtime command envelope")
	}
	t.Setenv("AICEBERG_EXTENSION_PREVIEW_ENABLED", "true")
	cfg := config.Config{APIBaseURL: endpoint, AgentMode: "hub", AgentID: 70, AgentClientID: 3,
		Agent: config.AgentCfg{Token: "fixture-extension-token"}}
	client := NewExtensionPreviewClient(cfg)
	if client == nil {
		t.Fatal("verified preview client unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(os.Getenv("AICEBERG_TEST_EXTENSION_RUNTIME_CA"))) {
		t.Fatal("fixture CA unavailable")
	}
	client.client.Transport.(*http.Transport).TLSClientConfig.RootCAs = roots
	ctx := t.Context()
	claim, ok, err := client.Claim(ctx, ticket)
	scenario := os.Getenv("AICEBERG_TEST_EXTENSION_RUNTIME_SCENARIO")
	if scenario == "before_claim" {
		if err != nil || ok || len(claim.Artifact) != 0 || len(claim.Manifest) != 0 {
			t.Fatalf("Agent received data for a revoked claim: %v", err)
		}
		return
	}
	if err != nil || !ok {
		t.Fatalf("Runtime claim unavailable: %v", err)
	}
	request, err := claim.Execution(ticket, 3, 70, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(ctx, time.UnixMilli(claim.ExpiresAtMS))
	defer cancel()
	batch, err := monitoring.NewExtensionExecutor(extensionprobe.Run).Run(ctx, request)
	if scenario == "sandbox_rejected" {
		if err == nil || len(batch.Records) != 0 {
			t.Fatal("trapping extension emitted records")
		}
		if err := client.Report(ctx, monitoring.ExtensionPreviewResult{Contract: monitoring.ExtensionPreviewContract,
			CommandID: ticket.CommandID, Ticket: ticket.Ticket, Status: "rejected"}); err != nil {
			t.Fatalf("Runtime did not acknowledge the rejected preview: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	wire, err := monitoring.EncodeRecords(batch, request.Definition, request.DefinitionScope, request.EvaluatedAtMS)
	if err != nil {
		t.Fatal(err)
	}
	err = client.Report(ctx, monitoring.ExtensionPreviewResult{Contract: monitoring.ExtensionPreviewContract,
		CommandID: ticket.CommandID, Ticket: ticket.Ticket, Status: "success", Records: wire})
	if scenario == "before_receipt" {
		if err != errExtensionPreviewTransport {
			t.Fatalf("Agent accepted a receipt after revocation: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, repeated, err := client.Claim(ctx, ticket); err != nil || repeated {
		t.Fatalf("Runtime allowed a second claim: %v", err)
	}
}
