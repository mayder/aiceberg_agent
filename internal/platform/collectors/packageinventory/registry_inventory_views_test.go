package packageinventory

import (
	"context"
	"errors"
	"testing"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

func TestRegistryInventoryViewsBudgetCountsEntriesWithoutDisplayNames(t *testing.T) {
	views := []string{"64", "32"}
	visible := securityinventory.Item{InstallationID: "visible"}
	read := func(_ context.Context, view string, available int) ([]securityinventory.Item, int, error) {
		switch view {
		case "64":
			if available != windowsInventoryLimit {
				t.Fatalf("unexpected budget for first view: %d", available)
			}
			return []securityinventory.Item{visible}, windowsInventoryLimit - 1, nil
		case "32":
			if available != 1 {
				t.Fatalf("hidden entries did not consume budget: %d", available)
			}
			return nil, 0, errRegistryInventoryLimit
		default:
			t.Fatalf("unexpected registry view: %s", view)
			return nil, 0, nil
		}
	}
	items, err := scanInventoryRegistryViews(t.Context(), views, read)
	if len(items) != 1 || items[0].InstallationID != visible.InstallationID || !errors.Is(err, errRegistryInventoryLimit) {
		t.Fatalf("expected a bounded incomplete observation with prior items: %+v, %v", items, err)
	}
}

func TestRegistryInventoryViewsStopsBetweenViewsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	views := []string{"64", "32"}
	reads := 0
	read := func(context.Context, string, int) ([]securityinventory.Item, int, error) {
		reads++
		cancel()
		return nil, 0, nil
	}
	_, err := scanInventoryRegistryViews(ctx, views, read)
	if reads != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation must stop the next registry view: %d reads, %v", reads, err)
	}
}
