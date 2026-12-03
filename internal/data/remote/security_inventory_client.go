package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/httpx"
	"github.com/you/aiceberg_agent/internal/common/inventoryrelay"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

const securityInventoryPath = inventoryrelay.Path

type SecurityInventoryClient struct {
	cfg     config.Config
	cl      *http.Client
	claimID string
}

func NewSecurityInventoryClient(cfg config.Config, claimID string) *SecurityInventoryClient {
	cl := httpx.NewClient(cfg, 12*time.Second)
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &SecurityInventoryClient{cfg: cfg, cl: cl, claimID: claimID}
}

func (c *SecurityInventoryClient) ForClaim(claimID string) *SecurityInventoryClient {
	client := *c
	client.claimID = claimID
	return &client
}

func (c *SecurityInventoryClient) SendPage(ctx context.Context, page securityinventory.Page) (securityinventory.Receipt, error) {
	var empty securityinventory.Receipt
	if !c.ownsScope(page.Scope) || len(c.claimID) != 32 {
		return empty, errors.New("security inventory delivery identity unavailable")
	}
	body, err := json.Marshal(page)
	if err != nil || len(body) > securityinventory.MaxPageBytes {
		return empty, securityinventory.ErrInventorySize
	}
	request, err := c.inventoryRequest(ctx, http.MethodPost, securityInventoryPath, body)
	if err != nil {
		return empty, err
	}
	request.Header.Set(inventoryrelay.ClaimHeader, c.claimID)
	response, err := c.cl.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		return empty, errors.New("security inventory transport failed")
	}
	defer response.Body.Close()
	return decodeInventoryReceipt(response)
}

func (c *SecurityInventoryClient) ownsScope(scope securityinventory.Scope) bool {
	return c.cfg.Agent.Token != "" && c.cfg.AgentClientID > 0 && c.cfg.AgentID > 0 &&
		scope.AgentID == int64(c.cfg.AgentID) && scope.ClientID == int64(c.cfg.AgentClientID)
}

func (c *SecurityInventoryClient) inventoryRequest(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	target := c.cfg.APIEndpoint(path)
	if c.cfg.Mode() == "relay" {
		target = strings.TrimRight(strings.TrimSpace(c.cfg.HubURL), "/") + path
	}
	if !httpx.VerifiedHTTPS(target, c.cfg.TLSInsecureSkip) {
		return nil, errors.New("security inventory delivery requires verified HTTPS")
	}
	request, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("security inventory request invalid")
	}
	identity := c.cfg.AgentIdentityHeader("")
	if identity == "" || c.cfg.Agent.Token == "" {
		return nil, errors.New("security inventory delivery identity unavailable")
	}
	httpx.SetAuth(request, c.cfg)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("X-Agent-Identity", identity)
	return request, nil
}

func decodeInventoryReceipt(response *http.Response) (securityinventory.Receipt, error) {
	const limit = 4096
	var receipt securityinventory.Receipt
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
		return receipt, securityinventory.ErrDeliveryUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(body) > limit || json.Unmarshal(body, &receipt) != nil {
		return securityinventory.Receipt{}, securityinventory.ErrDeliveryProtocol
	}
	if response.StatusCode == http.StatusForbidden && receipt.Status == "inventory_disabled" && len(receipt.MissingPages) == 0 {
		return securityinventory.Receipt{}, securityinventory.ErrInventoryDisabled
	}
	if !inventoryReceiptStatus(response.StatusCode, receipt.Status) ||
		(receipt.Status != "page_stored" && len(receipt.MissingPages) != 0) {
		return securityinventory.Receipt{}, securityinventory.ErrDeliveryProtocol
	}
	return receipt, nil
}

func inventoryReceiptStatus(httpStatus int, status string) bool {
	switch httpStatus {
	case http.StatusOK:
		return status == "apply" || status == "coverage_only" || status == "duplicate" || status == "superseded"
	case http.StatusAccepted:
		return status == "page_stored"
	case http.StatusConflict:
		return status == "baseline_required" || status == "inventory_revision_conflict" || status == "inventory_page_conflict"
	case http.StatusUnprocessableEntity:
		return status == "outside_capture_window"
	case http.StatusForbidden:
		return status == "inventory_generation_not_authorized" || status == "inventory_claim_required"
	default:
		return false
	}
}
