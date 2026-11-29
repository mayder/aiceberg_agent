package containers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

const (
	inventoryDockerLimit = 500
	inventoryDockerBytes = 4 << 20
)

var (
	inventoryDockerID       = regexp.MustCompile(`^[a-f0-9]{64}$`)
	inventoryImageName      = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?::[0-9]{1,5})?(?:/[a-z0-9]+(?:[._-]+[a-z0-9]+)*)*$`)
	errInventoryDockerLimit = errors.New("docker inventory exceeds observation limit")
)

type dockerInventoryRow struct {
	ID                      string `json:"Id"`
	Image                   string
	ImageID                 string
	State                   string
	Mounts                  []struct{ Destination string }
	ImageManifestDescriptor *struct {
		Digest    string
		MediaType string
		Platform  *struct {
			Architecture string
		}
	}
}

// ObserveDockerInventory collects identity only, from the configured local Unix socket.
func ObserveDockerInventory(ctx context.Context, socket string) ([]securityinventory.Item, string) {
	if !filepath.IsAbs(socket) {
		return nil, "unsupported"
	}
	info, err := os.Stat(socket)
	if err != nil {
		return nil, dockerInventoryReason(ctx, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return nil, "unsupported"
	}
	client := dockerClient(socket)
	defer client.CloseIdleConnections()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	rows, err := readDockerInventory(ctx, client)
	if err != nil {
		return nil, dockerInventoryReason(ctx, err)
	}

	items := make([]securityinventory.Item, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	reason := ""
	for _, row := range rows {
		switch row.State {
		case "running", "paused", "restarting":
		case "created", "exited", "dead", "removing":
			continue
		default:
			reason = "collector_error"
			continue
		}
		item, complete := dockerInventoryItem(row)
		if item.InstallationID == "" || seen[item.InstallationID] {
			reason = "collector_error"
			continue
		}
		if !complete && reason == "" {
			reason = "unsupported"
		}
		items = append(items, item)
		seen[item.InstallationID] = true
	}
	return items, reason
}

func dockerInventoryReason(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "timed_out"
	case errors.Is(err, errInventoryDockerLimit):
		return "truncated"
	case errors.Is(err, os.ErrPermission):
		return "permission_denied"
	case errors.Is(err, os.ErrNotExist):
		return "unsupported"
	default:
		return "collector_error"
	}
}

func readDockerInventory(ctx context.Context, client *http.Client) ([]dockerInventoryRow, error) {
	limit := url.Values{"all": {"0"}, "limit": {strconv.Itoa(inventoryDockerLimit + 1)}}
	return readDockerInventoryRows(ctx, client, limit)
}

func readDockerInventoryRows(ctx context.Context, client *http.Client, query url.Values) ([]dockerInventoryRow, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/json?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, os.ErrPermission
	}
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("docker inventory unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, inventoryDockerBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > inventoryDockerBytes {
		return nil, errInventoryDockerLimit
	}
	var rows []dockerInventoryRow
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, errors.New("docker inventory response is not an array")
	}
	if len(rows) > inventoryDockerLimit {
		return nil, errInventoryDockerLimit
	}
	return rows, nil
}

func dockerInventoryItem(row dockerInventoryRow) (securityinventory.Item, bool) {
	empty := securityinventory.Item{}
	origin := dockerInventoryRepository(row.Image)
	if !inventoryDockerID.MatchString(row.ID) || origin == "" || !validDockerInventoryDigest(row.ImageID) {
		return empty, false
	}
	digest := "config:" + row.ImageID
	arch := "unknown"
	descriptor := row.ImageManifestDescriptor
	manifest := descriptor != nil && validDockerInventoryDigest(descriptor.Digest) &&
		(descriptor.MediaType == "application/vnd.oci.image.manifest.v1+json" ||
			descriptor.MediaType == "application/vnd.docker.distribution.manifest.v2+json")
	if manifest {
		digest = descriptor.Digest
		if descriptor.Platform != nil && descriptor.Platform.Architecture != "" {
			arch = descriptor.Platform.Architecture
		}
	}
	id := sha256.Sum256([]byte("container_inventory\x00docker\x00" + row.ID))
	item := securityinventory.Item{
		InstallationID: hex.EncodeToString(id[:]), Operation: "present", Ecosystem: "oci",
		NativeName: origin, NativeVersion: digest, Architecture: arch,
	}
	if !item.ValidForBaseline() {
		return empty, false
	}
	return item, manifest
}

func validDockerInventoryDigest(value string) bool {
	return strings.HasPrefix(value, "sha256:") && inventoryDockerID.MatchString(value[len("sha256:"):])
}

func dockerInventoryRepository(ref string) string {
	name, digest, byDigest := strings.Cut(ref, "@")
	if byDigest && !validDockerInventoryDigest(digest) {
		return ""
	}
	if colon := strings.LastIndex(name, ":"); colon > strings.LastIndex(name, "/") {
		name = name[:colon]
	}
	if len(name) > 240 || name == "sha256" || inventoryDockerID.MatchString(name) || !inventoryImageName.MatchString(name) {
		return ""
	}
	first, _, hasPath := strings.Cut(name, "/")
	switch {
	case !hasPath:
		return "docker.io/library/" + name
	case !strings.ContainsAny(first, ".:") && first != "localhost":
		return "docker.io/" + name
	case first == "index.docker.io" || first == "docker.io":
		repository := strings.TrimPrefix(name, first+"/")
		if !strings.Contains(repository, "/") {
			repository = "library/" + repository
		}
		return "docker.io/" + repository
	default:
		return name
	}
}
