package packageinventory

import (
	"context"
	"errors"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

const windowsInventoryLimit = 4096

var errRegistryInventoryLimit = errors.New("inventory registry view exceeds limit")

func scanInventoryRegistryViews[View any](ctx context.Context, views []View,
	read func(context.Context, View, int) ([]securityinventory.Item, int, error)) ([]securityinventory.Item, error) {
	var items []securityinventory.Item
	var failures error
	remaining := windowsInventoryLimit
	for _, view := range views {
		if err := ctx.Err(); err != nil {
			return items, errors.Join(failures, err)
		}
		observed, visited, err := read(ctx, view, remaining)
		remaining -= visited
		items = append(items, observed...)
		failures = errors.Join(failures, err)
	}
	return items, failures
}
