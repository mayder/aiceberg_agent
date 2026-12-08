package app

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/channel"
	"github.com/you/aiceberg_agent/internal/domain/monitoring"
	"github.com/you/aiceberg_agent/internal/domain/usecase"
)

type extensionPreviewChannelFixture struct {
	claim   monitoring.ExtensionPreviewClaim
	claims  int
	reports []monitoring.ExtensionPreviewResult
}

type stalledExtensionPreviewClaim struct {
	started chan struct{}
	stopped chan struct{}
}

func (f stalledExtensionPreviewClaim) Claim(ctx context.Context, _ monitoring.ExtensionPreviewTicket) (monitoring.ExtensionPreviewClaim, bool, error) {
	f.started <- struct{}{}
	<-ctx.Done()
	f.stopped <- struct{}{}
	return monitoring.ExtensionPreviewClaim{}, false, ctx.Err()
}

func (f stalledExtensionPreviewClaim) Report(context.Context, monitoring.ExtensionPreviewResult) error {
	panic("a stalled claim cannot produce a preview result")
}

func TestExtensionPreviewWorkerKeepsOrdinaryChannelCommandsMoving(t *testing.T) {
	cfg, preview, _ := extensionPreviewNotificationFixture(t)
	preview = extensionWorkerTestEnvelope(preview, "preview-message")
	ordinary := extensionWorkerTestEnvelope(channel.Envelope{
		Mode: cfg.Mode(), AgentID: preview.AgentID, CommandID: "ordinary-collect",
		Payload: map[string]any{"code": channel.CommandCollectNow, "collect_now": []string{"metrics"}},
	}, "ordinary-message")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"commands": []channel.Envelope{preview, ordinary}})
	}))
	t.Cleanup(server.Close)
	cfg.APIBaseURL = server.URL
	fixture := stalledExtensionPreviewClaim{started: make(chan struct{}, 2), stopped: make(chan struct{}, 2)}
	submit, stop := startExtensionPreviewWorker(context.Background(), cfg, fixture, testBootstrapLogger{})
	t.Cleanup(stop)
	client := usecase.NewAgentChannelClient(cfg, testBootstrapLogger{})
	handled := make(chan string, 1)
	client.SetCommandHandler(func(_ context.Context, envelope channel.Envelope) error {
		if channelEnvelopeCode(envelope) == channel.CommandPreviewExtension {
			submit(envelope)
		} else {
			handled <- envelope.CommandID
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.SendEvent(ctx, channel.Envelope{Type: channel.TypeAck}); err != nil {
		t.Fatal(err)
	}
	awaitPreviewWorkerSignal(t, ctx, fixture.started, "preview never reached its claim")
	if len(handled) != 1 || <-handled != ordinary.CommandID || len(fixture.stopped) != 0 {
		t.Fatal("ordinary channel command waited for the stalled preview")
	}
	for range 4 {
		submit(preview)
	}
	stop()
	if len(fixture.started) != 0 || len(fixture.stopped) != 1 {
		t.Fatal("worker did not cancel the claim and leave queued previews unclaimed")
	}
}

func extensionWorkerTestEnvelope(envelope channel.Envelope, messageID string) channel.Envelope {
	envelope.ContractID = channel.ContractID
	envelope.SchemaVersion = channel.SchemaVersion
	envelope.Type = channel.TypeCommand
	envelope.MessageID = messageID
	envelope.TimestampUTC = time.Now().UTC().Format(time.RFC3339Nano)
	envelope.CorrelationID = envelope.CommandID
	envelope.Attempt = 1
	return envelope
}

func awaitPreviewWorkerSignal(t *testing.T, ctx context.Context, signal <-chan struct{}, failure string) {
	t.Helper()
	select {
	case <-signal:
	case <-ctx.Done():
		t.Fatal(failure)
	}
}

func (f *extensionPreviewChannelFixture) Claim(context.Context, monitoring.ExtensionPreviewTicket) (monitoring.ExtensionPreviewClaim, bool, error) {
	f.claims++
	return f.claim, f.claims == 1, nil
}

func (f *extensionPreviewChannelFixture) Report(_ context.Context, result monitoring.ExtensionPreviewResult) error {
	f.reports = append(f.reports, result)
	return nil
}

func TestExtensionPreviewChannelExecutesOnlyAfterAuthenticatedClaim(t *testing.T) {
	cfg, envelope, fixture := extensionPreviewNotificationFixture(t)
	for i := 0; i < 2; i++ {
		if err := handleChannelExtensionPreview(context.Background(), cfg, fixture, envelope, monitoring.RunSignedExtension); err != nil {
			t.Fatal(err)
		}
	}
	if fixture.claims != 2 || len(fixture.reports) != 1 || fixture.reports[0].Status != "success" {
		t.Fatalf("expected one execution for two deliveries: %d claims, %d results", fixture.claims, len(fixture.reports))
	}
	batch, err := monitoring.DecodeRecords(fixture.reports[0].Records)
	if err != nil || len(batch.Records) != 1 || string(batch.Records[0].Value) != "17" {
		t.Fatalf("unexpected preview records: %v", err)
	}
}

func TestExtensionPreviewChannelRejectsUnboundAndExpiredWork(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*channel.Envelope, *extensionPreviewChannelFixture)
	}{
		{"agent", func(env *channel.Envelope, _ *extensionPreviewChannelFixture) { env.AgentID = "71" }},
		{"relay", func(env *channel.Envelope, _ *extensionPreviewChannelFixture) { env.Mode = "relay" }},
		{"unexpected payload", func(env *channel.Envelope, _ *extensionPreviewChannelFixture) { env.Payload["artifact"] = "unexpected" }},
		{"other tenant", func(_ *channel.Envelope, f *extensionPreviewChannelFixture) { f.claim.ClientID++ }},
		{"other executor", func(_ *channel.Envelope, f *extensionPreviewChannelFixture) { f.claim.ExecutorID++ }},
		{"other check", func(_ *channel.Envelope, f *extensionPreviewChannelFixture) { f.claim.CheckID++ }},
		{"expired", func(_ *channel.Envelope, f *extensionPreviewChannelFixture) { f.claim.ExpiresAtMS = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, env, f := extensionPreviewNotificationFixture(t)
			tc.edit(&env, f)
			_ = handleChannelExtensionPreview(context.Background(), cfg, f, env, monitoring.RunSignedExtension)
			if len(f.reports) != 0 {
				t.Fatal("wrongly scoped preview returned a result")
			}
		})
	}
	cfg, envelope, fixture := extensionPreviewNotificationFixture(t)
	fixture.claim.SignatureHex = strings.Repeat("0", 128)
	if err := handleChannelExtensionPreview(context.Background(), cfg, fixture, envelope, monitoring.RunSignedExtension); err != nil ||
		len(fixture.reports) != 1 || fixture.reports[0].Status != "rejected" || len(fixture.reports[0].Records) != 0 {
		t.Fatal("invalid signature should yield only a bounded rejection")
	}
}

func extensionPreviewNotificationFixture(t *testing.T) (config.Config, channel.Envelope, *extensionPreviewChannelFixture) {
	t.Helper()
	const itemKey = "v1:c:3:a:52:check:72:custom:reading"
	const module = "AGFzbQEAAAABBgFgAX8BfwMCAQAFBAEBAQEHFgIGbWVtb3J5AgAJdHJhbnNmb3JtAAAKBgEEACAACw=="
	artifact, err := base64.StdEncoding.DecodeString(module)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(artifact)
	m := monitoring.ExtensionManifest{
		Contract: monitoring.ExtensionManifestContract, SchemaVersion: 1, ClientID: 3, ID: "inspect.exporter",
		PublisherID: "inspect", Revision: 4, SDKVersion: 1, OS: runtime.GOOS, Arch: runtime.GOARCH,
		KeyID: "test-1", SHA256: hex.EncodeToString(digest[:]), Capabilities: []string{"metrics.emit"},
		Dependencies: []monitoring.ExtensionDependency{}, Limits: monitoring.ExtensionLimits{WallMS: 1000, CPUMS: 250, MemoryBytes: 65536, OutputBytes: 1024},
	}
	raw := encodePreviewTestJSON(t, m)
	manifestDigest := sha256.Sum256(raw)
	hash := hex.EncodeToString(manifestDigest[:])
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	sig := ed25519.Sign(key, []byte(monitoring.ExtensionManifestContract+"\n"+hash+"\n"))
	now := time.Now()
	env := channel.Envelope{Mode: channel.ModeHub, AgentID: "70", CommandID: "extension-preview-1",
		Payload: map[string]any{"code": channel.CommandPreviewExtension, "ticket": strings.Repeat("a", 64)}}
	claim := monitoring.ExtensionPreviewClaim{
		Contract: monitoring.ExtensionPreviewContract, CommandID: env.CommandID, ClientID: 3, AssetID: 52, CheckID: 72, ExecutorID: 70,
		EvaluatedAtMS: now.UnixMilli(), ExpiresAtMS: now.Add(20 * time.Second).UnixMilli(),
		Manifest: raw, Artifact: artifact, SignatureHex: hex.EncodeToString(sig),
		Authority: monitoring.ExtensionPreviewClaimSigner{
			ID: m.ID, PublisherID: m.PublisherID, Revision: m.Revision, ManifestSHA256: hash, KeyID: m.KeyID, PublicKey: key.Public().(ed25519.PublicKey),
		},
		ItemKeys: []string{itemKey}, Input: encodePreviewTestJSON(t, map[string]int{itemKey: 17}),
		DefinitionScope: monitoring.DefinitionAuthority{ClientID: 3, AssetID: 52, CheckIDs: []int64{72}},
		Definition: encodePreviewTestJSON(t, monitoring.Definition{SchemaVersion: 1, Revision: 5, ClientID: 3, AssetID: 52, Items: []monitoring.ItemDefinition{{
			Key: itemKey, CheckID: 72, Metric: "reading", Source: "custom", Kind: "collected",
			ValueType: "integer", Unit: "none", FreshnessSec: 60, HistoryDays: 1, Enabled: true, DependsOn: []string{},
		}}}),
	}
	return config.Config{AgentMode: "hub", AgentID: 70, AgentClientID: 3}, env, &extensionPreviewChannelFixture{claim: claim}
}

func encodePreviewTestJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
