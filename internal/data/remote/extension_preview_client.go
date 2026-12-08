package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/httpx"
	"github.com/you/aiceberg_agent/internal/domain/monitoring"
)

var errExtensionPreviewTransport = errors.New("monitoring_extension_preview_transport_failed")
var errExtensionPreviewTransient = errors.New("monitoring_extension_preview_transport_interrupted")

type ExtensionPreviewClient struct {
	cfg      config.Config
	endpoint string
	client   *http.Client
}

func NewExtensionPreviewClient(cfg config.Config) *ExtensionPreviewClient {
	endpoint := cfg.APIEndpoint(monitoring.ExtensionPreviewAPIPath)
	if !config.ExtensionPreviewEnabled(cfg) || !httpx.VerifiedHTTPS(endpoint, cfg.TLSInsecureSkip) {
		return nil
	}
	client := httpx.NewClient(cfg, 3*time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &ExtensionPreviewClient{cfg: cfg, endpoint: endpoint, client: client}
}

func (c *ExtensionPreviewClient) Claim(ctx context.Context, ticket monitoring.ExtensionPreviewTicket) (monitoring.ExtensionPreviewClaim, bool, error) {
	var claim monitoring.ExtensionPreviewClaim
	request := struct {
		Action string `json:"action"`
		monitoring.ExtensionPreviewTicket
	}{Action: "claim", ExtensionPreviewTicket: ticket}
	claimed, err := c.exchangePreview(ctx, request, &claim)
	return claim, claimed, err
}

func (c *ExtensionPreviewClient) Report(ctx context.Context, result monitoring.ExtensionPreviewResult) error {
	type resultReceipt struct {
		Contract  string `json:"contract"`
		CommandID string `json:"command_id"`
		Accepted  bool   `json:"accepted"`
	}
	var receipt resultReceipt
	request := struct {
		Action string `json:"action"`
		monitoring.ExtensionPreviewResult
	}{Action: "result", ExtensionPreviewResult: result}
	ok, err := c.exchangePreview(ctx, request, &receipt)
	if errors.Is(err, errExtensionPreviewTransient) {
		// Runtime accepts the same result idempotently. Keep the existing
		// ticket deadline and never retry the single-use claim or the extension.
		timer := time.NewTimer(100 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return errExtensionPreviewTransport
		case <-timer.C:
			receipt = resultReceipt{}
			ok, err = c.exchangePreview(ctx, request, &receipt)
		}
	}
	if err != nil || !ok || !receipt.Accepted || receipt.CommandID != result.CommandID || receipt.Contract != monitoring.ExtensionPreviewContract {
		return errExtensionPreviewTransport
	}
	return nil
}

func (c *ExtensionPreviewClient) exchangePreview(ctx context.Context, input, output any) (bool, error) {
	body, err := json.Marshal(input)
	if err != nil || len(body) > monitoring.MaxExtensionPreviewResult+1024 {
		return false, errExtensionPreviewTransport
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return false, errExtensionPreviewTransport
	}
	req.Header.Set("Content-Type", "application/json")
	httpx.SetAuth(req, c.cfg)
	if identity := c.cfg.AgentIdentityHeader(""); identity != "" {
		req.Header.Set("X-Agent-Identity", identity)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return false, errExtensionPreviewTransient
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNoContent {
		return false, nil
	}
	if resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout {
		return false, errExtensionPreviewTransient
	}
	if resp.StatusCode != http.StatusOK {
		return false, errExtensionPreviewTransport
	}
	wire, err := io.ReadAll(io.LimitReader(resp.Body, monitoring.MaxExtensionPreviewClaim+1))
	if err != nil {
		return false, errExtensionPreviewTransient
	}
	if len(wire) > monitoring.MaxExtensionPreviewClaim {
		return false, errExtensionPreviewTransport
	}
	decoder := json.NewDecoder(bytes.NewReader(wire))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return false, errExtensionPreviewTransient
		}
		return false, errExtensionPreviewTransport
	}
	if decoder.Decode(new(any)) != io.EOF {
		return false, errExtensionPreviewTransport
	}
	return true, nil
}
