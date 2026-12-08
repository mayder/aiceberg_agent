package monitoring

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	ExtensionPreviewContract  = "monitoring.extension-preview.v1"
	ExtensionPreviewAPIPath   = "/v1/agent/extension-preview"
	MaxExtensionPreviewClaim  = 320 << 10
	MaxExtensionPreviewResult = 64 << 10
)

var (
	ErrExtensionPreviewClaim  = errors.New("monitoring_extension_preview_claim_invalid")
	extensionPreviewCommandID = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
	extensionPreviewTicket    = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// ExtensionPreviewTicket is the entire application payload on the command
// channel. The authenticated API serves the approved bytes after a claim.
type ExtensionPreviewTicket struct {
	CommandID string `json:"command_id"`
	Ticket    string `json:"ticket"`
}

func (t ExtensionPreviewTicket) Valid() bool {
	return extensionPreviewCommandID.MatchString(t.CommandID) && extensionPreviewTicket.MatchString(t.Ticket)
}

type ExtensionPreviewClaim struct {
	Contract        string                      `json:"contract"`
	CommandID       string                      `json:"command_id"`
	ClientID        int64                       `json:"client_id"`
	AssetID         int64                       `json:"asset_id"`
	CheckID         int64                       `json:"check_id"`
	ExecutorID      int64                       `json:"executor_id"`
	EvaluatedAtMS   int64                       `json:"evaluated_at_ms"`
	ExpiresAtMS     int64                       `json:"expires_at_ms"`
	Manifest        []byte                      `json:"manifest"`
	Artifact        []byte                      `json:"artifact"`
	SignatureHex    string                      `json:"signature_hex"`
	Authority       ExtensionPreviewClaimSigner `json:"authority"`
	Definition      json.RawMessage             `json:"definition"`
	DefinitionScope DefinitionAuthority         `json:"definition_scope"`
	ItemKeys        []string                    `json:"item_keys"`
	Input           json.RawMessage             `json:"input"`
}

// ExtensionPreviewClaimSigner contains the server-resolved approval, never
// type information or trust material from the channel notification.
type ExtensionPreviewClaimSigner struct {
	ID                 string            `json:"id"`
	PublisherID        string            `json:"publisher_id"`
	Revision           int64             `json:"revision"`
	ManifestSHA256     string            `json:"manifest_sha256"`
	KeyID              string            `json:"key_id"`
	PublicKey          ed25519.PublicKey `json:"public_key"`
	ActiveDependencies map[string]int64  `json:"active_dependencies"`
}

func (c ExtensionPreviewClaim) Execution(ticket ExtensionPreviewTicket, clientID, executorID int64, now time.Time) (ExtensionExecution, error) {
	ms := now.UnixMilli()
	if !ticket.Valid() || c.Contract != ExtensionPreviewContract || c.CommandID != ticket.CommandID ||
		clientID <= 0 || executorID <= 0 || c.ClientID != clientID || c.ExecutorID != executorID ||
		c.AssetID <= 0 || c.CheckID <= 0 || c.EvaluatedAtMS <= 0 || c.EvaluatedAtMS > ms+5000 ||
		c.ExpiresAtMS <= ms || c.ExpiresAtMS <= c.EvaluatedAtMS || c.ExpiresAtMS-c.EvaluatedAtMS > 30_000 ||
		c.DefinitionScope.ClientID != clientID || c.DefinitionScope.AssetID != c.AssetID {
		return ExtensionExecution{}, ErrExtensionPreviewClaim
	}
	prefix := fmt.Sprintf("v1:c:%d:a:%d:check:%d:custom:", c.ClientID, c.AssetID, c.CheckID)
	for _, key := range c.ItemKeys {
		if len(key) > 192 || !strings.HasPrefix(key, prefix) {
			return ExtensionExecution{}, ErrExtensionPreviewClaim
		}
	}
	d, err := DecodeDefinition(c.Definition)
	if err != nil {
		return ExtensionExecution{}, ErrExtensionPreviewClaim
	}
	a := c.Authority
	return ExtensionExecution{
		Manifest: c.Manifest, Artifact: c.Artifact, SignatureHex: c.SignatureHex,
		Definition: d, DefinitionScope: c.DefinitionScope, ItemKeys: c.ItemKeys, Input: c.Input, EvaluatedAtMS: c.EvaluatedAtMS,
		Authority: ExtensionAuthority{
			ClientID: clientID, ID: a.ID, PublisherID: a.PublisherID, Revision: a.Revision, KeyID: a.KeyID,
			ManifestSHA256: a.ManifestSHA256, PublicKey: a.PublicKey, ActiveDependencies: a.ActiveDependencies,
			Capabilities: []string{"metrics.emit"},
		},
	}, nil
}

type ExtensionPreviewResult struct {
	Contract  string          `json:"contract"`
	CommandID string          `json:"command_id"`
	Ticket    string          `json:"ticket"`
	Status    string          `json:"status"`
	Records   json.RawMessage `json:"records,omitempty"`
}
