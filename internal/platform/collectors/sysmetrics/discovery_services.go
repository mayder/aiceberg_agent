package sysmetrics

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/you/aiceberg_agent/internal/platform/collectors/serviceretirement"
)

func collectSystemdDiscoveryServices(ctx context.Context) ([]serviceSnap, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	inventory, err := serviceretirement.SystemdDiscoverySnapshot(ctx)
	if err != nil {
		return nil, err
	}
	return serviceSnapshots(inventory), nil
}

func collectServicesWindows(ctx context.Context) []serviceSnap {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	inventory, err := serviceretirement.WindowsServiceSnapshot(ctx)
	if err != nil {
		return nil
	}
	return serviceSnapshots(inventory)
}

func serviceSnapshots(inventory map[string]string) []serviceSnap {
	services := make([]serviceSnap, 0, len(inventory))
	for _, name := range slices.Sorted(maps.Keys(inventory)) {
		services = append(services, serviceSnap{Name: name, Status: inventory[name]})
	}
	return services
}
