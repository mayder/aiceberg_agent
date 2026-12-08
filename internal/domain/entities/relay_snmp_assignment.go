package entities

import (
	"encoding/json"
	"errors"

	"github.com/you/aiceberg_agent/internal/domain/monitoring"
)

var (
	ErrRelayAssignmentFenced             = errors.New("relay assignment result fenced")
	ErrRelayAssignmentRetentionFull      = errors.New("fenced relay assignment storage full")
	ErrRelayAssignmentRetentionConflict  = errors.New("fenced relay assignment storage conflict")
	ErrRelayAssignmentCredentialDeferred = errors.New(RelayAssignmentCredentialDeferred)
)

const RelayAssignmentCredentialDeferred = "relay_credential_deferred"

type RelaySNMPOffer struct {
	Status  string `json:"status"`
	CheckID int64  `json:"check_id"`
	Epoch   uint64 `json:"epoch"`
}

type RelaySNMPAssignment struct {
	Status string                              `json:"status"`
	Grant  monitoring.CollectorAssignmentGrant `json:"grant"`
	Job    json.RawMessage                     `json:"job"`
}
