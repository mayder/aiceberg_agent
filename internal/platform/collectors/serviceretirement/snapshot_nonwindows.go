//go:build !windows

package serviceretirement

import (
	"context"
	"errors"
)

func WindowsServiceSnapshot(context.Context) (map[string]string, error) {
	return nil, errors.New("service enumeration requires Windows")
}
