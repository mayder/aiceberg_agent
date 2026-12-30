package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/httpx"
)

const productivityPath = "/v1/agent/productivity-report"

var productivityEnvelope = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,120}$`)

// ProductivitySample is supplied explicitly by the caller. The transport
// accepts no arbitrary metadata, credentials or user identity in the body.
type ProductivitySample struct {
	EnvelopeID string
	ObservedAt time.Time
	Usage      string
	CPUPercent float64
}

type ProductivityClient struct {
	cfg config.Config
	cl  *http.Client
}

func NewProductivityClient(cfg config.Config) *ProductivityClient {
	cl := httpx.NewClient(cfg, 10*time.Second)
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &ProductivityClient{cfg: cfg, cl: cl}
}

func (sample ProductivitySample) body() ([]byte, error) {
	if !productivityEnvelope.MatchString(sample.EnvelopeID) || sample.ObservedAt.IsZero() ||
		!(sample.CPUPercent >= 0 && sample.CPUPercent <= 100) {
		return nil, errors.New("invalid productivity sample")
	}
	switch sample.Usage {
	case "active", "idle", "locked", "offline":
	default:
		return nil, errors.New("invalid productivity state")
	}
	return json.Marshal(map[string]any{
		"envelope_id": sample.EnvelopeID,
		"observed_at": sample.ObservedAt.UTC().Format(time.RFC3339),
		"session":     map[string]string{"state": sample.Usage},
		"metrics":     map[string]float64{"cpu_percent": sample.CPUPercent},
	})
}

// Send performs one explicit delivery. A disabled feature is a terminal
// refusal to store. A transport error never implies an acknowledgement.
func (c *ProductivityClient) Send(ctx context.Context, sample ProductivitySample) (bool, error) {
	target := c.cfg.APIEndpoint(productivityPath)
	identity := c.cfg.AgentIdentityHeader("")
	if (c.cfg.AgentMode != "direct" && c.cfg.AgentMode != "hub") || !httpx.VerifiedHTTPS(target, c.cfg.TLSInsecureSkip) ||
		c.cfg.Agent.Token == "" || identity == "" || c.cfg.AgentID <= 0 || c.cfg.AgentClientID <= 0 {
		return false, errors.New("productivity transport unavailable")
	}
	body, err := sample.body()
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return false, errors.New("invalid productivity endpoint")
	}
	httpx.SetAuth(req, c.cfg)
	req.Header.Set("X-Agent-Identity", identity)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.cl.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, errors.New("productivity transport failed")
	}
	defer resp.Body.Close()
	return c.receipt(resp, sample.EnvelopeID)
}

func (c *ProductivityClient) receipt(resp *http.Response, envelope string) (bool, error) {
	var ack struct {
		Agent    int    `json:"agente_id"`
		Client   int    `json:"cliente_id"`
		Status   string `json:"status"`
		Stored   *bool  `json:"stored"`
		Envelope string `json:"envelope_id"`
		Reason   string `json:"reason"`
	}
	const limit = 4096
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if resp.StatusCode != http.StatusOK || err != nil || len(raw) > limit ||
		json.Unmarshal(raw, &ack) != nil || ack.Status != "ok" || ack.Stored == nil ||
		ack.Agent != c.cfg.AgentID || ack.Client != c.cfg.AgentClientID {
		return false, errors.New("invalid productivity receipt")
	}
	if !*ack.Stored && ack.Reason == "feature_disabled" && ack.Envelope == "" {
		return false, nil
	}
	if !*ack.Stored || ack.Envelope != envelope || ack.Reason != "" {
		return false, errors.New("unconfirmed productivity envelope")
	}
	return true, nil
}
