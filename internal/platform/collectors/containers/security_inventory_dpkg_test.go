package containers

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDockerDPKGContainerID(t *testing.T) {
	id := bytes.Repeat([]byte{0xab}, 32)
	instance := dockerDPKGPrefix + base64.RawURLEncoding.EncodeToString(id)
	if decoded, ok := DockerDPKGContainerID(instance); !ok || decoded != strings.Repeat("ab", 32) {
		t.Fatalf("complete ID did not round trip: %q, %t", decoded, ok)
	}
	for _, invalid := range []string{instance + "=", instance[:len(instance)-1], dockerDPKGPrefix + strings.Repeat("A", 42) + "B"} {
		if _, ok := DockerDPKGContainerID(invalid); ok {
			t.Errorf("invalid identity accepted: %q", invalid)
		}
	}
}

func TestObserveDockerDPKGRejectsChangedDatabase(t *testing.T) {
	id := strings.Repeat("a", 64)
	var reads int
	filter := `{"id":["` + id + `"]}`
	client := &http.Client{Transport: inventoryTestTransport(func(req *http.Request) (*http.Response, error) {
		var body io.Reader
		if req.Method != http.MethodGet {
			t.Fatalf("unexpected write request: %s", req.Method)
		}
		switch req.URL.Path {
		case "/containers/json":
			if req.URL.Query().Get("filters") != filter || req.URL.Query().Get("all") != "0" {
				t.Fatalf("unexpected list filters: %s", req.URL)
			}
			body = strings.NewReader(`[{"Id":"` + id + `","State":"running"}]`)
		case "/containers/" + id + "/archive":
			if req.URL.Query().Get("path") != "/var/lib/dpkg/status" {
				t.Fatalf("unexpected archive file: %s", req.URL)
			}
			content := "previous"
			if reads == 1 {
				content = "changed"
			}
			reads++
			body = dpkgTestArchive(t, content, tar.Header{Name: "status", Mode: 0600, Size: int64(len(content))})
		default:
			t.Fatalf("unexpected Docker API: %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body)}, nil
	})}
	if data, err := observeDockerDPKG(context.Background(), client, id); err == nil || data != nil || reads != 2 {
		t.Fatalf("changed database was accepted: %d bytes, %d reads, %v", len(data), reads, err)
	}
}

func TestDockerDPKGArchiveRejectsLinksAndExtraEntries(t *testing.T) {
	for name, headers := range map[string][]tar.Header{
		"unexpected path": {{Name: "other", Size: 1}},
		"symbolic link":   {{Name: "status", Typeflag: tar.TypeSymlink, Linkname: "other"}},
		"extra entry":     {{Name: "status", Size: 1}, {Name: "other", Size: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			if data, err := dockerInventoryArchive(dpkgTestArchive(t, "x", headers...), "status", inventoryDPKGBytes); err == nil || data != nil {
				t.Fatalf("unexpected archive accepted: %q, %v", data, err)
			}
		})
	}
}

func dpkgTestArchive(t *testing.T, content string, headers ...tar.Header) *bytes.Buffer {
	t.Helper()
	out := new(bytes.Buffer)
	archive := tar.NewWriter(out)
	for _, header := range headers {
		if err := archive.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
		if header.Size > 0 {
			if _, err := io.WriteString(archive, content); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return out
}
