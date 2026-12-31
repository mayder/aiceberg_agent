package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/httpx"
	"github.com/you/aiceberg_agent/internal/data/local/safefile"
	"github.com/you/aiceberg_agent/internal/domain/browserjourney"
	"github.com/you/aiceberg_agent/internal/domain/entities"
)

type AgentlessHubClient struct {
	cfg     config.Config
	cl      *http.Client
	jmxJava jmxJavaReadiness
}

type AgentlessFetchOptions struct {
	CommandID     string
	CorrelationID string
	CheckIDs      []int
}

// AgentlessCommandBlockedError carries a safe reason for an empty, scoped job pull.
type AgentlessCommandBlockedError struct{ code string }

func (e *AgentlessCommandBlockedError) Error() string { return e.code }

type agentlessBlockedCheck struct {
	CheckID int    `json:"check_id"`
	Code    string `json:"code"`
}

func agentlessDispatchReason(code string) string {
	switch code {
	case "diagnostic_probe_authorization_revoked", "diagnostic_probe_execution_inactive",
		"diagnostic_probe_target_changed", "diagnostic_probe_not_dispatchable",
		"snmp_credential_reference_required", "snmp_binding_scope_invalid",
		"snmp_v1_pilot_disabled", "snmp_v1_agent_update_required", "snmp_profile_version_unsupported":
		return code
	default:
		return "agentless_job_blocked"
	}
}

func NewAgentlessHubClient(cfg config.Config) *AgentlessHubClient {
	return &AgentlessHubClient{
		cfg: cfg,
		cl:  httpx.NewClient(cfg, 12*time.Second),
	}
}

func (c *AgentlessHubClient) FetchJobs(ctx context.Context, limit int, lock bool, lockSec int) ([]entities.AgentlessJob, error) {
	return c.FetchJobsWithOptions(ctx, limit, lock, lockSec, AgentlessFetchOptions{})
}

func (c *AgentlessHubClient) FetchJobsWithOptions(ctx context.Context, limit int, lock bool, lockSec int, opts AgentlessFetchOptions) ([]entities.AgentlessJob, error) {
	endpoint := c.cfg.APIEndpoint("/v1/hub-agentless/jobs")
	params := url.Values{}
	params.Set("limit", strconv.Itoa(limit))
	params.Set("probe_capability", "openmetrics-v1")
	params.Set("jolokia_capability", "jolokia-v1")
	params.Set("collector_preview_capability", "collector-preview-v1")
	if safefile.CheckPrivate(config.AgentlessHTTPProbeProfilesFile(), config.MaxHTTPProbeProfileBytes) == nil {
		params.Set("http_probe_auth_capability", "http-probe-auth-v1")
	}

	if safefile.CheckPrivateCredential(config.AgentlessPostgresProfilesFile(), config.MaxSQLProbeProfileBytes) == nil {
		params.Set("postgresql_capability", "postgresql-v1")
	}
	if ipmiProbeReady() {
		params.Set("ipmi_capability", "ipmi-v1")
	}
	if c.jmxProbeReady(ctx) {
		params.Set("jmx_probe_capability", "jmx-probe-v1")
	}
	if browserRunnerAvailable(ctx) {
		params.Set("browser_probe_capability", "browser-probe-v1")
	}
	if safefile.CheckPrivate(config.AgentlessTelnetTargetsFile(), config.MaxTelnetTargetsBytes) == nil {
		params.Set("telnet_probe_capability", "telnet-probe-v1")
	}
	if safefile.CheckPrivateCredential(config.AgentlessMySQLProfilesFile(), config.MaxSQLProbeProfileBytes) == nil {
		params.Set("mysql_probe_capability", "mysql-probe-v1")
	}
	if safefile.CheckPrivate(config.AgentlessSSHProfilesFile(), config.MaxSSHProfileBytes) == nil {
		params.Set("ssh_capability", "ssh-probe-v1")
	}
	if safefile.CheckPrivate(config.AgentlessVCenterProfilesFile(), config.MaxVCenterProfileBytes) == nil {
		params.Set("vcenter_capability", "vcenter-v1")
	}
	if lock {
		params.Set("lock", "1")
		params.Set("lock_sec", strconv.Itoa(lockSec))
	} else {
		params.Set("lock", "0")
	}
	commandID := strings.TrimSpace(opts.CommandID)
	checkIDs := joinPositiveInts(opts.CheckIDs)
	if c.cfg.AgentlessRespectDueAt && commandID == "" && checkIDs == "" {
		params.Set("due_grace_sec", "0")
	}
	if commandID != "" {
		params.Set("command_id", commandID)
	}
	if correlationID := strings.TrimSpace(opts.CorrelationID); correlationID != "" {
		params.Set("correlation_id", correlationID)
	}
	if checkIDs != "" {
		params.Set("check_ids", checkIDs)
	}
	if c.canResolveSNMPCredentials(endpoint) {
		params.Set("credential_mode", entities.AgentlessCredentialReferenceV1)
		params.Set("diagnostic_credential_mode", entities.AgentlessCredentialReferenceV1)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	c.setAgentHeaders(req)
	resp, err := c.cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("jobs http %d", resp.StatusCode)
	}
	var out struct {
		Status        string                  `json:"status"`
		Count         int                     `json:"count"`
		Jobs          []entities.AgentlessJob `json:"jobs"`
		CorrelationID string                  `json:"correlation_id"`
		BlockedChecks []agentlessBlockedCheck `json:"blocked_checks"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("invalid agentless jobs response")
	}
	if len(out.Jobs) == 0 && strings.TrimSpace(opts.CommandID) != "" &&
		(strings.TrimSpace(opts.CorrelationID) == "" || out.CorrelationID == strings.TrimSpace(opts.CorrelationID)) {
		for _, blocked := range out.BlockedChecks {
			if blocked.CheckID > 0 && slices.Contains(opts.CheckIDs, blocked.CheckID) {
				return nil, &AgentlessCommandBlockedError{code: agentlessDispatchReason(blocked.Code)}
			}
		}
	}
	for i := range out.Jobs {
		job := &out.Jobs[i]
		if job.CredentialDelivery != "" && job.SNMP != nil {
			profile := job.SNMP.WithoutCredential()
			job.SNMP = &profile
		}
	}
	return out.Jobs, nil
}

func ipmiProbeReady() bool {
	binary, file := config.AgentlessIPMISettings()
	if binary == "" || safefile.CheckPrivate(file, config.MaxIPMIProfileBytes) != nil {
		return false
	}
	_, err := exec.LookPath(binary)
	return err == nil
}

func browserRunnerAvailable(ctx context.Context) bool {
	socket := config.AgentlessBrowserRunnerSocket()
	if socket == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	dialer := net.Dialer{}
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socket)
			},
			DisableKeepAlives: true, MaxResponseHeaderBytes: browserjourney.MaxWire,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	// An empty request tests the existing route without starting a journey.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://browser-runner"+browserjourney.RunPath, http.NoBody)
	if err != nil {
		return false
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusBadRequest && res.ContentLength == 0
}

func joinPositiveInts(values []int) string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value > 0 {
			out = append(out, strconv.Itoa(value))
		}
	}
	return strings.Join(out, ",")
}

func (c *AgentlessHubClient) SendObservations(ctx context.Context, list []entities.AgentlessObservation) error {
	if len(list) == 0 {
		return nil
	}
	sendStarted := time.Now().UTC().Format(time.RFC3339Nano)
	payload := make(map[string]any)
	obs := make([]map[string]any, 0, len(list))
	for _, o := range list {
		item := map[string]any{
			"delivery_timing": map[string]any{"version": "agentless_delivery_v1", "hub_send_started_at": sendStarted, "segment_finished_at": o.ObservedAt.UTC().Format(time.RFC3339Nano)},
			"check_id":        o.CheckID,
			"status":          o.Status,
			"latency_ms":      o.LatencyMs,
			"code":            o.Code,
			"message":         o.Message,
			"payload_json":    o.Payload,
			"observed_at":     o.ObservedAt.Format("2006-01-02 15:04:05"),
		}
		if o.MonitoringSamples != nil {
			item["monitoring_samples_v1"] = o.MonitoringSamples
		}
		if o.ProbeReport != nil {
			item["probe_report_v1"] = o.ProbeReport
		}
		if o.CollectionKind != "" {
			item["snmp_collection_kind"] = o.CollectionKind
			item["collection_kind"] = o.CollectionKind
		}
		if o.CommandID != "" {
			item["command_id"] = o.CommandID
		}
		if o.CorrelationID != "" {
			item["correlation_id"] = o.CorrelationID
		}
		if o.SegmentID != "" {
			item["segment_id"] = o.SegmentID
			item["is_partial"] = o.IsPartial
			item["is_final"] = o.IsFinal
		}
		if o.SegmentSeq > 0 {
			item["segment_seq"] = o.SegmentSeq
		}
		if o.SegmentStartedAt != nil && !o.SegmentStartedAt.IsZero() {
			item["segment_started_at"] = o.SegmentStartedAt.Format("2006-01-02 15:04:05")
		}
		if start := o.CollectionStart(); start != nil {
			item["delivery_timing"].(map[string]any)["collection_started_at"] = start.UTC().Format(time.RFC3339Nano)
		}
		if key := o.DeliveryDedupeKey(); key != "" {
			item["dedupe_key"] = key
		}
		if o.EndpointID != nil {
			item["endpoint_id"] = *o.EndpointID
		}
		obs = append(obs, item)
	}
	payload["observations"] = obs
	raw, err := json.Marshal(payload)
	if err != nil {
		return &AgentlessDeliveryError{PayloadRejected: true}
	}

	url := c.cfg.APIEndpoint("/v1/hub-agentless/observations")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return &AgentlessDeliveryError{cause: err}
	}
	req.Header.Set("Content-Type", "application/json")
	c.setAgentHeaders(req)
	resp, err := c.cl.Do(req)
	if err != nil {
		return &AgentlessDeliveryError{cause: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return &AgentlessDeliveryError{HTTPStatus: resp.StatusCode, PayloadRejected: resp.StatusCode == 400 || resp.StatusCode == 413 || resp.StatusCode == 422}
	}
	return confirmAgentlessDelivery(resp.Body, len(list))
}

func confirmAgentlessDelivery(body io.Reader, expected int) error {
	limited := &io.LimitedReader{R: body, N: (1 << 20) + 1}
	decoder := json.NewDecoder(limited)
	var ack struct {
		Status       string `json:"status"`
		Saved        *int   `json:"saved"`
		Failed       int    `json:"failed"`
		FailureClass string `json:"failure_class"`
	}
	if decoder.Decode(&ack) != nil || decoder.Decode(new(any)) != io.EOF || limited.N == 0 {
		return &AgentlessDeliveryError{}
	}
	if ack.Status != "ok" || ack.Failed != 0 || ack.Saved == nil || *ack.Saved != expected {
		return &AgentlessDeliveryError{PayloadRejected: ack.Failed > 0 && ack.FailureClass == "payload"}
	}
	return nil
}

func (c *AgentlessHubClient) setAgentHeaders(req *http.Request) {
	httpx.SetAuth(req, c.cfg)
	if identityHeader := c.cfg.AgentIdentityHeader(""); identityHeader != "" {
		req.Header.Set("X-Agent-Identity", identityHeader)
	}
}
