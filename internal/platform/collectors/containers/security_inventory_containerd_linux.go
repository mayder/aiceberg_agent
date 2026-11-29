package containers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

const (
	containerdInventoryRows  = 500
	containerdInventoryBytes = 256 * 1024
)

var (
	containerdInventoryNamespace = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,52}$`)
	containerdInventoryID        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	errContainerdInventoryLimit  = errors.New("containerd inventory exceeds observation limit")
)

// ContainerdInventoryNamespace keeps coverage scoped to one explicitly authorized namespace.
func ContainerdInventoryNamespace(instance string) (string, bool) {
	namespace, ok := strings.CutPrefix(instance, "containerd.")
	return namespace, ok && containerdInventoryNamespace.MatchString(namespace)
}

// ObserveContainerdInventory reads only active tasks and locally verified OCI manifests.
func ObserveContainerdInventory(ctx context.Context, binary, socket, namespace string) ([]securityinventory.Item, string) {
	run, reason := localInventoryCtr(ctx, binary, socket, namespace)
	if reason != "" {
		return nil, reason
	}
	return observeContainerdInventory(run, namespace, ctx)
}

func localInventoryCtr(ctx context.Context, binary, socket, namespace string) (inventoryCtr, string) {
	if !filepath.IsAbs(socket) || !containerdInventoryNamespace.MatchString(namespace) {
		return nil, "unsupported"
	}
	info, err := os.Stat(socket)
	if err != nil {
		return nil, containerdInventoryReason(ctx, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return nil, "unsupported"
	}
	if binary == "" {
		binary = "ctr"
	}
	return func(args ...string) ([]byte, error) {
		return runInventoryCtr(ctx, binary, socket, namespace, args...)
	}, ""
}

type inventoryCtr func(...string) ([]byte, error)

func observeContainerdInventory(run inventoryCtr, namespace string, ctx context.Context) ([]securityinventory.Item, string) {
	tasks, err := inventoryCtrRows(run, []string{"TASK", "PID", "STATUS"}, "tasks", "list")
	if err != nil {
		return nil, containerdInventoryReason(ctx, err)
	}
	active := make(map[string]bool, len(tasks))
	for id, task := range tasks {
		switch strings.ToUpper(task[2]) {
		case "RUNNING", "PAUSED", "PAUSING":
			active[id] = true
		case "CREATED", "STOPPED":
		default:
			return nil, "collector_error"
		}
	}
	if len(active) == 0 {
		return nil, ""
	}
	images, err := inventoryCtrRows(run, []string{"CONTAINER", "IMAGE", "RUNTIME"}, "containers", "list")
	if err != nil {
		return nil, containerdInventoryReason(ctx, err)
	}
	return containerdInventoryItems(ctx, run, namespace, active, images)
}

func inventoryCtrRows(run inventoryCtr, header []string, args ...string) (map[string][]string, error) {
	raw, err := run(args...)
	if err != nil {
		return nil, err
	}
	lines := nonEmptyLines(raw)
	if len(lines) == 0 || strings.Join(strings.Fields(lines[0]), " ") != strings.Join(header, " ") {
		return nil, errors.New("unknown containerd inventory output")
	}
	if len(lines)-1 > containerdInventoryRows {
		return nil, errContainerdInventoryLimit
	}
	rows := make(map[string][]string, len(lines)-1)
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) != len(header) || !containerdInventoryID.MatchString(fields[0]) || rows[fields[0]] != nil {
			return nil, errors.New("invalid containerd inventory row")
		}
		rows[fields[0]] = fields
	}
	return rows, nil
}

func containerdInventoryItems(ctx context.Context, run inventoryCtr, namespace string, active map[string]bool,
	images map[string][]string) ([]securityinventory.Item, string) {
	items := make([]securityinventory.Item, 0, len(active))
	architectures := make(map[string]string)
	reason := ""
	for _, id := range slices.Sorted(maps.Keys(active)) {
		if ctx.Err() != nil {
			return items, containerdInventoryReason(ctx, ctx.Err())
		}
		row := images[id]
		if row == nil {
			reason = "collector_error"
			continue
		}
		_, digest, pinned := strings.Cut(row[1], "@")
		repository := dockerInventoryRepository(row[1])
		if !pinned || repository == "" {
			if reason == "" {
				reason = "unsupported"
			}
			continue
		}
		arch, ok := architectures[digest]
		if !ok {
			arch = containerdManifestArchitecture(run, digest)
			architectures[digest] = arch
		}
		domainID := sha256.Sum256([]byte("container_inventory\x00containerd\x00" + namespace + "\x00" + id))
		item := securityinventory.Item{InstallationID: hex.EncodeToString(domainID[:]), Operation: "present",
			Ecosystem: "oci", NativeName: repository, NativeVersion: digest, Architecture: arch}
		if arch == "" || !item.ValidForBaseline() {
			if reason == "" {
				reason = "unsupported"
			}
			continue
		}
		items = append(items, item)
	}
	if ctx.Err() != nil {
		return items, containerdInventoryReason(ctx, ctx.Err())
	}
	return items, reason
}

func containerdManifestArchitecture(run inventoryCtr, digest string) string {
	var manifest struct {
		SchemaVersion int               `json:"schemaVersion"`
		MediaType     string            `json:"mediaType"`
		ArtifactType  string            `json:"artifactType"`
		Layers        []json.RawMessage `json:"layers"`
		Config        struct {
			MediaType string `json:"mediaType"`
			Digest    string `json:"digest"`
		} `json:"config"`
	}
	if !readInventoryCtrBlob(run, digest, &manifest) || manifest.SchemaVersion != 2 || manifest.ArtifactType != "" || manifest.Layers == nil {
		return ""
	}
	switch manifest.MediaType {
	case "application/vnd.oci.image.manifest.v1+json", "application/vnd.docker.distribution.manifest.v2+json":
	default:
		return ""
	}
	switch manifest.Config.MediaType {
	case "application/vnd.oci.image.config.v1+json", "application/vnd.docker.container.image.v1+json":
	default:
		return ""
	}
	var config struct {
		Architecture string `json:"architecture"`
		OS           string `json:"os"`
	}
	if !readInventoryCtrBlob(run, manifest.Config.Digest, &config) || config.OS != "linux" {
		return ""
	}
	return config.Architecture
}

func readInventoryCtrBlob(run inventoryCtr, digest string, target any) bool {
	if !validDockerInventoryDigest(digest) {
		return false
	}
	raw, err := run("content", "get", digest)
	if err != nil {
		return false
	}
	hash := sha256.Sum256(raw)
	return "sha256:"+hex.EncodeToString(hash[:]) == digest && json.Unmarshal(raw, target) == nil
}

func containerdInventoryReason(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "timed_out"
	case errors.Is(err, errContainerdInventoryLimit):
		return "truncated"
	case errors.Is(err, os.ErrPermission):
		return "permission_denied"
	case errors.Is(err, os.ErrNotExist), errors.Is(err, exec.ErrNotFound):
		return "unsupported"
	default:
		return "collector_error"
	}
}

func runInventoryCtr(ctx context.Context, binary, socket, namespace string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, binary, append([]string{"--address", socket, "--namespace", namespace}, args...)...)
	var stdout, stderr inventoryCtrOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if stdout.truncated {
		return nil, errContainerdInventoryLimit
	}
	if err != nil && strings.Contains(strings.ToLower(stderr.buffer.String()), "permission denied") {
		return nil, os.ErrPermission
	}
	return stdout.buffer.Bytes(), err
}

type inventoryCtrOutput struct {
	buffer    bytes.Buffer
	truncated bool
}

func (b *inventoryCtrOutput) Write(p []byte) (int, error) {
	remaining := containerdInventoryBytes - b.buffer.Len()
	if len(p) > remaining {
		b.truncated = true
		n, _ := b.buffer.Write(p[:remaining])
		return n, errContainerdInventoryLimit
	}
	return b.buffer.Write(p)
}
