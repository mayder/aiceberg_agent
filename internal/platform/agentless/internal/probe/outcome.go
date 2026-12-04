package probe

import (
	"context"
	"errors"
	"net"
)

var ErrBudget = errors.New("monitoring_probe_budget_exhausted")

// Failure classifies a protocol-specific error without putting it on the wire.
type Failure uint8

const (
	Configuration Failure = iota + 1
	Connection
	Response
	Cancelled
	Deadline
	Budget
	UnsupportedVersion
)

// Outcome applies the common receipt rules before classifying an adapter error.
func Outcome(ctx context.Context, status, code string, partial bool, cause error, class Failure) (outcome, reason string) {
	var networkError net.Error
	switch {
	case code == "unknown_type":
		return "unsupported", "protocol"
	case partial:
		return "partial", "segment"
	case status == "ok":
		return "ok", "none"
	case errors.Is(ctx.Err(), context.Canceled) || errors.Is(cause, context.Canceled):
		return "cancelled", "cancelled"
	case errors.Is(context.Cause(ctx), ErrBudget):
		return "timeout", "budget"
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(cause, context.DeadlineExceeded),
		errors.As(cause, &networkError) && networkError.Timeout():
		return "timeout", "deadline"
	}
	switch code {
	case "invalid_probe_policy", "missing_endpoint", "snmp_credential_unavailable":
		return "failed", "configuration"
	}
	switch class {
	case Configuration:
		return "failed", "configuration"
	case Connection:
		return "failed", "connection"
	case Response:
		return "failed", "response"
	case Cancelled:
		return "cancelled", "cancelled"
	case Deadline:
		return "timeout", "deadline"
	case Budget:
		return "timeout", "budget"
	case UnsupportedVersion:
		return "unsupported", "version"
	}
	return "failed", "execution"
}
