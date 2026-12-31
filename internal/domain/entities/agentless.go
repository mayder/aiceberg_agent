package entities

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/monitoring"
)

type AgentlessConfig map[string]any

func (c *AgentlessConfig) UnmarshalJSON(b []byte) error {
	raw := bytes.TrimSpace(b)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		*c = nil
		return nil
	}
	switch raw[0] {
	case '{':
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		*c = AgentlessConfig(m)
		return nil
	case '[':
		// Backend pode enviar lista vazia. Para o agente, tratamos como config vazia.
		var arr []any
		if err := json.Unmarshal(raw, &arr); err != nil {
			return err
		}
		*c = AgentlessConfig{}
		return nil
	default:
		// fallback: tenta mapa
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		*c = AgentlessConfig(m)
		return nil
	}
}

type AgentlessEndpoint struct {
	ID       int    `json:"id"`
	Tipo     string `json:"tipo"`
	Endereco string `json:"endereco"`
	Porta    *int   `json:"porta,omitempty"`
	TLSSNI   string `json:"tls_sni,omitempty"`
}

type AgentlessSnmpProfile struct {
	BindingID      int    `json:"binding_id"`
	ProfileID      int    `json:"profile_id"`
	Version        string `json:"version"`
	Community      string `json:"community,omitempty"`
	V3User         string `json:"v3_user,omitempty"`
	V3AuthProtocol string `json:"v3_auth_protocol,omitempty"`
	V3AuthPassword string `json:"v3_auth_password,omitempty"`
	V3PrivProtocol string `json:"v3_priv_protocol,omitempty"`
	V3PrivPassword string `json:"v3_priv_password,omitempty"`
	ContextName    string `json:"context_name,omitempty"`
	Port           int    `json:"port,omitempty"`
	TimeoutMs      int    `json:"timeout_ms,omitempty"`
	TimeBudgetMs   int    `json:"time_budget_ms,omitempty"`
	Retries        int    `json:"retries,omitempty"`
}

const AgentlessCredentialReferenceV1 = "reference-v1"

// WithoutCredential keeps the scheduling and target metadata only.
func (p AgentlessSnmpProfile) WithoutCredential() AgentlessSnmpProfile {
	return AgentlessSnmpProfile{BindingID: p.BindingID, ProfileID: p.ProfileID, Version: p.Version,
		Port: p.Port, TimeoutMs: p.TimeoutMs, TimeBudgetMs: p.TimeBudgetMs, Retries: p.Retries}
}

type AgentlessSnmpVendorOIDProfile struct {
	ProfileKey      string `json:"profile_key,omitempty"`
	ProfileVersion  string `json:"profile_version,omitempty"`
	Vendor          string `json:"vendor,omitempty"`
	Family          string `json:"family,omitempty"`
	Model           string `json:"model,omitempty"`
	SourceMIB       string `json:"source_mib,omitempty"`
	MatchedBy       string `json:"matched_by,omitempty"`
	MatchSource     string `json:"match_source,omitempty"`
	LastValidatedAt string `json:"last_validated_at,omitempty"`
	Applied         bool   `json:"applied,omitempty"`
}

type AgentlessSnmpOIDSpec struct {
	Name         string `json:"name,omitempty"`
	OID          string `json:"oid"`
	Label        string `json:"label,omitempty"`
	Metric       string `json:"metric,omitempty"`
	SourceMIB    string `json:"source_mib,omitempty"`
	Unit         string `json:"unit,omitempty"`
	CanonicalKey string `json:"canonical_key,omitempty"`
}

type AgentlessJob struct {
	CheckID             int                      `json:"check_id"`
	AtivoID             int                      `json:"ativo_id"`
	ClienteID           int                      `json:"cliente_id"`
	Tipo                string                   `json:"tipo"`
	Nome                string                   `json:"nome,omitempty"`
	IntervalSec         int                      `json:"interval_sec"`
	BaseIntervalSec     int                      `json:"base_interval_sec,omitempty"`
	ProbePolicy         *monitoring.ProbePolicy  `json:"probe_policy_v1,omitempty"`
	CredentialDelivery  string                   `json:"credential_delivery,omitempty"`
	TimeoutMs           int                      `json:"timeout_ms"`
	CollectionKind      string                   `json:"snmp_collection_kind,omitempty"`
	CollectionKindAlias string                   `json:"collection_kind,omitempty"`
	SegmentID           string                   `json:"segment_id,omitempty"`
	CollectionProfile   string                   `json:"collection_profile,omitempty"`
	FetchMode           string                   `json:"fetch_mode,omitempty"`
	TimeBudgetMs        int                      `json:"time_budget_ms,omitempty"`
	SNMPMaxRows         int                      `json:"snmp_max_rows,omitempty"`
	IncludeGroups       []string                 `json:"include_groups,omitempty"`
	ExcludeGroups       []string                 `json:"exclude_groups,omitempty"`
	CommandID           string                   `json:"command_id,omitempty"`
	CorrelationID       string                   `json:"correlation_id,omitempty"`
	CollectorPreview    *CollectorPreviewRequest `json:"collector_preview_v1,omitempty"`
	Retries             int                      `json:"retries"`
	FailThreshold       int                      `json:"fail_threshold"`
	SuccessThresh       int                      `json:"success_threshold"`
	Config              AgentlessConfig          `json:"config"`
	Endpoint            *AgentlessEndpoint       `json:"endpoint,omitempty"`
	SNMP                *AgentlessSnmpProfile    `json:"snmp,omitempty"`
}

type CollectorPreviewRequest struct {
	ItemKey string `json:"item_key"`
	Unit    string `json:"unit"`
}

type AgentlessObservation struct {
	ID               string         `json:"id"`
	CheckID          int            `json:"check_id"`
	Status           string         `json:"status"`
	LatencyMs        int            `json:"latency_ms,omitempty"`
	Code             string         `json:"code,omitempty"`
	Message          string         `json:"message,omitempty"`
	Payload          map[string]any `json:"payload_json,omitempty"`
	ObservedAt       time.Time      `json:"observed_at"`
	CollectionKind   string         `json:"snmp_collection_kind,omitempty"`
	CommandID        string         `json:"command_id,omitempty"`
	CorrelationID    string         `json:"correlation_id,omitempty"`
	SegmentID        string         `json:"segment_id,omitempty"`
	SegmentSeq       int            `json:"segment_seq,omitempty"`
	IsPartial        bool           `json:"is_partial,omitempty"`
	IsFinal          bool           `json:"is_final,omitempty"`
	SegmentStartedAt *time.Time     `json:"segment_started_at,omitempty"`
	DedupeKey        string         `json:"dedupe_key,omitempty"`
	EndpointID       *int           `json:"endpoint_id,omitempty"`
	CreatedAt        time.Time      `json:"created_at"`

	MonitoringSamples *monitoring.Batch                    `json:"monitoring_samples_v1,omitempty"`
	ProbeReport       *monitoring.ProbeReport              `json:"probe_report_v1,omitempty"`
	Assignment        *monitoring.CollectorAssignmentGrant `json:"collector_assignment_v1,omitempty"`

	// CollectionStartedAt measures unsegmented probes without changing the delivery stream.
	CollectionStartedAt *time.Time `json:"collection_started_at,omitempty"`
}

// DeliveryDedupeKey derives a stable wire key for observations already in the outbox.
func (o AgentlessObservation) DeliveryDedupeKey() string {
	if o.DedupeKey != "" {
		return o.DedupeKey
	}
	if o.ID == "" || o.CheckID <= 0 {
		return ""
	}
	return fmt.Sprintf("check:%d|observation:%x", o.CheckID, sha256.Sum256([]byte(o.ID)))
}
