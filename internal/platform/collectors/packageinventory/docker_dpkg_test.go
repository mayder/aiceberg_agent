package packageinventory

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/you/aiceberg_agent/internal/platform/collectors/containers"
)

func TestParseContainerDPKG(t *testing.T) {
	installed := "Package: php8.4-fpm\nStatus: install ok installed\nArchitecture: amd64\nVersion: 8.4.20-1\nDescription: ignored\n continued\n"
	configOnly := "Package: old-package\nStatus: deinstall ok config-files\n"
	partial := "Package: broken-package\nStatus: install reinstreq installed\nArchitecture: amd64\nVersion: 1\n"
	got, err := parseContainerDPKG([]byte(installed + "\n" + configOnly + "\n" + partial))
	if err != nil || !got.partial || len(got.items) != 1 {
		t.Fatalf("unexpected observation %+v, %v", got, err)
	}
	item := got.items[0]
	if item.Ecosystem != "dpkg" || item.NativeName != "php8.4-fpm" || item.NativeVersion != "8.4.20-1" || item.Architecture != "amd64" || item.Product != "" {
		t.Fatalf("incorrect package projection %+v", item)
	}
	for _, invalid := range []string{
		"", strings.TrimSuffix(installed, "\n"),
		installed + "Package: duplicate\n",
		strings.Replace(partial, "reinstreq installed", "reinstreq unknown", 1),
	} {
		if _, err := parseContainerDPKG([]byte(invalid)); err == nil {
			t.Errorf("invalid package database accepted: %q", invalid)
		}
	}
}

func TestDockerDPKGFromLocalDaemon(t *testing.T) {
	socket := os.Getenv("AICEBERG_TEST_DOCKER_DPKG_SOCKET")
	id := os.Getenv("AICEBERG_TEST_DOCKER_DPKG_ID")
	if socket == "" || id == "" {
		t.Skip("requires an authorized Debian-based lab container")
	}
	data, reason := containers.ObserveDockerDPKG(context.Background(), socket, id)
	if reason != "" {
		t.Fatalf("Docker package database unavailable (%s)", reason)
	}
	got, err := parseContainerDPKG(data)
	if err != nil || got.partial || len(got.items) == 0 {
		t.Fatalf("expected complete inventory, got %d items, partial %t, error %v", len(got.items), got.partial, err)
	}
	for _, item := range got.items {
		if item.NativeName == "dpkg" && item.NativeVersion != "" {
			t.Logf("observed %d installed packages through Docker Engine", len(got.items))
			return
		}
	}
	t.Fatal("dpkg absent from the installed package inventory")
}
