package securityinventory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPagesMatchWebInventoryFixture(t *testing.T) {
	root := os.Getenv("AICEBERG_WEB_ROOT")
	if root == "" {
		t.Skip("set AICEBERG_WEB_ROOT to verify the shared Web inventory fixture")
	}
	raw, err := os.ReadFile(filepath.Join(root, "docs", "contracts", "fixtures", "agent-security-inventory-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string][]Page
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"baseline", "delta", "partial", "windows_without_version"} {
		t.Run(name, func(t *testing.T) {
			verifyWebPages(t, fixture[name])
		})
	}
}

func TestBuildPagesLimitsUnknownVersionToWindowsRegistryHost(t *testing.T) {
	header, item := fixtureHeader(), fixtureItem(1)
	item.Ecosystem, item.NativeVersion = "windows_registry", ""
	if _, err := BuildPages(header, []Item{item}); err != ErrInvalidItem {
		t.Fatalf("missing version accepted on a non-registry surface: %v", err)
	}
	header.Surface = Surface{Source: "windows_registry", Instance: "host", OS: "windows", OSRelease: "10.0.20348", Architecture: "amd64"}
	item.Ecosystem = "rpm"
	if _, err := BuildPages(header, []Item{item}); err != ErrInvalidItem {
		t.Fatalf("versionless RPM item accepted: %v", err)
	}
}

func verifyWebPages(t *testing.T, published []Page) {
	t.Helper()
	if len(published) == 0 {
		t.Fatal("missing shared inventory pages")
	}
	manifest := sha256.New()
	var items []Item
	for _, page := range published {
		digest := digestItems(page.Items)
		if digest != page.PageSHA256 {
			t.Fatal("Go and Web differ on the item digest")
		}
		_, _ = manifest.Write([]byte(digest))
		items = append(items, page.Items...)
	}
	if got := hex.EncodeToString(manifest.Sum(nil)); got != published[0].InventorySHA256 {
		t.Fatal("Go and Web differ on the inventory digest")
	}
	reversed := slices.Clone(items)
	slices.Reverse(reversed)
	built, err := BuildPages(published[0].Header, reversed)
	if err != nil || len(built) != 1 || built[0].Header != published[0].Header || !slices.Equal(items, built[0].Items) {
		t.Fatalf("failed to build the same inventory in canonical order: %v", err)
	}
	if len(published) == 1 && built[0].InventorySHA256 != published[0].InventorySHA256 {
		t.Fatal("builder emitted a different manifest from the shared Web fixture")
	}
}

func TestBuildPagesWithEscapedLabelsRespectsBothBounds(t *testing.T) {
	items := make([]Item, MaxPageItems+1)
	label := strings.Repeat("<", 255)
	for index := range items {
		items[index] = fixtureItem(index + 1)
		items[index].Vendor, items[index].Product, items[index].NativeName, items[index].NativeVersion = label, label, label, label
	}
	pages, err := BuildPages(fixtureHeader(), items)
	if err != nil || len(pages) < 3 {
		t.Fatalf("expected the byte limit to split pages earlier than the item limit: %v", err)
	}
	count := 0
	for index, page := range pages {
		wire, err := json.Marshal(page)
		if err != nil || len(wire) > MaxPageBytes || len(page.Items) > MaxPageItems ||
			page.Page != index+1 || page.PageCount != len(pages) {
			t.Fatalf("unexpected page %d: %d bytes, %d items, %v", index+1, len(wire), len(page.Items), err)
		}
		count += len(page.Items)
	}
	if count != len(items) {
		t.Fatal("inventory was truncated")
	}
}

func TestBuildPagesRejectsDuplicateInvalidAndOversizeCaptures(t *testing.T) {
	header := fixtureHeader()
	item := fixtureItem(1)
	if _, err := BuildPages(header, []Item{item, item}); err != ErrInvalidItem {
		t.Fatalf("duplicate installation: %v", err)
	}
	item.Operation = "remove"
	if _, err := BuildPages(header, []Item{item}); err != ErrInvalidItem {
		t.Fatalf("removal in baseline: %v", err)
	}
	if _, err := BuildPages(header, make([]Item, MaxPageItems*MaxPages+1)); err != ErrInventorySize {
		t.Fatalf("item ceiling: %v", err)
	}
	header.CapturedAt = "2026-11-28T14:00:00.250Z"
	if _, err := BuildPages(header, nil); err != ErrInvalidHeader {
		t.Fatalf("unsupported timestamp precision: %v", err)
	}
	header = fixtureHeader()
	header.Contract = "agent.security-inventory.v2"
	if _, err := BuildPages(header, nil); err != ErrInvalidHeader {
		t.Fatalf("unsupported contract version: %v", err)
	}
}

func TestBuildPagesEmitsAnEmptyArrayForUnavailableInventory(t *testing.T) {
	header := fixtureHeader()
	header.Coverage, header.Reason = "unavailable", "permission_denied"
	pages, err := BuildPages(header, nil)
	if err != nil || len(pages) != 1 || pages[0].Items == nil || len(pages[0].Items) != 0 {
		t.Fatalf("expected a single unavailable receipt with an empty array: %v", err)
	}
	if _, err := BuildPages(header, []Item{fixtureItem(1)}); err != ErrInvalidHeader {
		t.Fatalf("unavailable capture with content: %v", err)
	}
}

func fixtureHeader() Header {
	return Header{Kind: "baseline", Scope: Scope{ClientID: 3, AgentID: 18, AssetID: 72},
		Surface:    Surface{Source: "rpm", Instance: "host", OS: "linux", OSRelease: "9.6", Architecture: "x86_64"},
		Generation: 2, Revision: 1, CollectionID: "fixture-inventory-id", CapturedAt: "2026-11-28T14:00:00Z", Coverage: "complete"}
}

func fixtureItem(index int) Item {
	return Item{InstallationID: fmt.Sprintf("%064x", index), Operation: "present", Ecosystem: "rpm",
		NativeName: "php-fpm", NativeVersion: "1:8.4.20-2.el9", Architecture: "x86_64"}
}
