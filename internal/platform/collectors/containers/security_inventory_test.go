package containers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const inventoryFixtureManifest = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func TestDockerSecurityInventoryUsesManifestAndDropsContainerMetadata(t *testing.T) {
	var row dockerInventoryRow
	raw := `{"Id":"` + strings.Repeat("a", 64) + `","Image":"docker.io/php:8.3","ImageID":"sha256:` + strings.Repeat("c", 64) + `",
		"State":"running","Command":"private command","Labels":{"private":"metadata"},
		"ImageManifestDescriptor":{"Digest":"` + inventoryFixtureManifest + `","MediaType":"application/vnd.oci.image.manifest.v1+json","Platform":{"Architecture":"arm64"}}}`
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		t.Fatal(err)
	}
	item, complete := dockerInventoryItem(row)
	if !complete || item.NativeVersion != inventoryFixtureManifest || item.NativeName != "docker.io/library/php" || item.Architecture != "arm64" {
		t.Fatalf("unexpected inventory item: %+v", item)
	}
	wire, err := json.Marshal(item)
	if err != nil || strings.Contains(string(wire), "private") || strings.Contains(string(wire), row.ID) {
		t.Fatalf("unexpected inventory payload: %s %v", wire, err)
	}
	row.ImageManifestDescriptor.MediaType = "application/vnd.oci.image.index.v1+json"
	fallback, complete := dockerInventoryItem(row)
	if complete || fallback.NativeVersion != "config:"+row.ImageID || fallback.InstallationID != item.InstallationID {
		t.Fatalf("image config digest mistaken for manifest: %+v", fallback)
	}
}

func TestDockerSecurityInventoryReadBounds(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		want error
	}{
		{"empty", "[]", nil},
		{"over count", "[" + strings.Repeat("{},", inventoryDockerLimit) + "{}]", errInventoryDockerLimit},
		{"over bytes", strings.Repeat(" ", inventoryDockerBytes+1), errInventoryDockerLimit},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/containers/json" || r.URL.Query().Get("all") != "0" ||
					r.URL.Query().Get("limit") != "501" {
					t.Errorf("unexpected invocation: %s %s", r.Method, r.URL)
				}
				_, _ = io.WriteString(w, test.body)
			}))
			defer server.Close()
			client := server.Client()
			base := client.Transport
			client.Transport = inventoryTestTransport(func(req *http.Request) (*http.Response, error) {
				req.URL.Host = server.Listener.Addr().String()
				return base.RoundTrip(req)
			})
			_, err := readDockerInventory(context.Background(), client)
			if !errors.Is(err, test.want) {
				t.Fatalf("got %v, want %v", err, test.want)
			}
		})
	}
}

type inventoryTestTransport func(*http.Request) (*http.Response, error)

func (f inventoryTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestDockerSecurityInventoryNative(t *testing.T) {
	socket := os.Getenv("AICEBERG_TEST_DOCKER_SOCKET")
	wantDigest := os.Getenv("AICEBERG_TEST_DOCKER_MANIFEST")
	if socket == "" || wantDigest == "" {
		t.Skip("requires local Docker fixture socket and manifest")
	}
	items, reason := ObserveDockerInventory(context.Background(), socket)
	for _, item := range items {
		if item.NativeName == "docker.io/library/php" && item.NativeVersion == wantDigest {
			return
		}
	}
	t.Fatalf("fixture image missing: %d observed items, coverage reason %q", len(items), reason)
}
