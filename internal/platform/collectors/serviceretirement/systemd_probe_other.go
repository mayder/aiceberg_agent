//go:build !linux

package serviceretirement

import (
	"context"
	"errors"
)

func SystemdAbsenceProbe() (func(context.Context, string) (bool, error), error) {
	return nil, errors.New("systemd is unavailable")
}

func SystemdDiscoverySnapshot(context.Context) (map[string]string, error) {
	return nil, errors.New("systemd is unavailable")
}
