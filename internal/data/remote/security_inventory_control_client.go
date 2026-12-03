package remote

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

type SecurityInventoryBinding struct {
	securityinventory.Binding
	Claimed      bool                                    `json:"claimed"`
	ManagedGrant *securityinventory.ManagedRegistryGrant `json:"managed_grant,omitempty"`
}

type SecurityInventoryCursor struct {
	Asset    int64  `json:"after_asset"`
	Source   string `json:"after_source"`
	Instance string `json:"after_instance"`
}

func (c *SecurityInventoryClient) FetchBindings(ctx context.Context, cursor *SecurityInventoryCursor) ([]SecurityInventoryBinding, *SecurityInventoryCursor, error) {
	path := securityInventoryPath + "/bindings"
	if cursor != nil {
		path += "?" + (url.Values{"after_asset": {strconv.FormatInt(cursor.Asset, 10)},
			"after_source": {cursor.Source}, "after_instance": {cursor.Instance}}).Encode()
	}
	request, err := c.inventoryRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	var reply struct {
		Status   string                     `json:"status"`
		Bindings []SecurityInventoryBinding `json:"bindings"`
		Next     *SecurityInventoryCursor   `json:"next"`
	}
	status, err := c.readControlReply(request, &reply)
	if err != nil {
		return nil, nil, err
	}
	if status == http.StatusForbidden && reply.Status == "inventory_disabled" {
		return nil, nil, securityinventory.ErrInventoryDisabled
	}
	if status != http.StatusOK || reply.Status != "ok" || len(reply.Bindings) > 100 {
		return nil, nil, securityinventory.ErrDeliveryProtocol
	}
	for _, binding := range reply.Bindings {
		if !binding.Valid() || !c.ownsScope(binding.Scope) {
			return nil, nil, securityinventory.ErrDeliveryProtocol
		}
	}
	if reply.Next != nil {
		if len(reply.Bindings) != 100 {
			return nil, nil, securityinventory.ErrDeliveryProtocol
		}
		last := reply.Bindings[99]
		if *reply.Next != (SecurityInventoryCursor{Asset: last.Scope.AssetID, Source: last.Source, Instance: last.Instance}) ||
			(cursor != nil && *reply.Next == *cursor) {
			return nil, nil, securityinventory.ErrDeliveryProtocol
		}
	}
	return reply.Bindings, reply.Next, nil
}

func (c *SecurityInventoryClient) ClaimBinding(ctx context.Context, binding securityinventory.Binding) error {
	if !binding.Valid() || !c.ownsScope(binding.Scope) || len(c.claimID) != 32 {
		return securityinventory.ErrProducerState
	}
	body, err := json.Marshal(struct {
		securityinventory.Binding
		Claim string `json:"claim_id"`
	}{binding, c.claimID})
	if err != nil {
		return err
	}
	request, err := c.inventoryRequest(ctx, http.MethodPost, securityInventoryPath+"/claim", body)
	if err != nil {
		return err
	}
	var reply struct {
		securityinventory.Binding
		Status string `json:"status"`
	}
	status, err := c.readControlReply(request, &reply)
	if err != nil {
		return err
	}
	if status == http.StatusForbidden && reply.Status == "inventory_disabled" {
		return securityinventory.ErrInventoryDisabled
	}
	if (status == http.StatusConflict && reply.Status == "inventory_claim_conflict") ||
		(status == http.StatusForbidden && reply.Status == "inventory_generation_not_authorized") {
		return securityinventory.ErrReconcile
	}
	if status != http.StatusOK || reply.Status != "claimed" || reply.Binding != binding {
		return securityinventory.ErrDeliveryProtocol
	}
	return nil
}

func (c *SecurityInventoryClient) readControlReply(request *http.Request, dest any) (int, error) {
	const maxBytes = 64 * 1024
	response, err := c.cl.Do(request)
	if err != nil {
		if request.Context().Err() != nil {
			return 0, request.Context().Err()
		}
		return 0, securityinventory.ErrDeliveryUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
		return 0, securityinventory.ErrDeliveryUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil || len(raw) > maxBytes || json.Unmarshal(raw, dest) != nil {
		return 0, securityinventory.ErrDeliveryProtocol
	}
	return response.StatusCode, nil
}
