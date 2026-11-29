package containers

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	dockerDPKGPrefix   = "docker-dpkg."
	inventoryDPKGBytes = 4 << 20
	dpkgStatusPath     = "/var/lib/dpkg/status"
)

// DockerDPKGContainerID decodes the full immutable container ID from its
// authorized surface. Truncated IDs and container names are not selectors.
func DockerDPKGContainerID(instance string) (string, bool) {
	return dockerInventoryContainerID(instance, dockerDPKGPrefix)
}

func dockerInventoryContainerID(instance, prefix string) (string, bool) {
	value, ok := strings.CutPrefix(instance, prefix)
	if !ok || len(value) != 43 {
		return "", false
	}
	id, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(id) != 32 {
		return "", false
	}
	return hex.EncodeToString(id), true
}

// ObserveDockerDPKG reads only the package status file through a local Docker
// socket. It never executes commands or extracts an archive to disk.
func ObserveDockerDPKG(ctx context.Context, socket, containerID string) ([]byte, string) {
	client, reason := localDockerInventoryClient(ctx, socket, containerID)
	if reason != "" {
		return nil, reason
	}
	defer client.CloseIdleConnections()
	data, err := observeDockerDPKG(ctx, client, containerID)
	if err != nil {
		return nil, dockerInventoryReason(ctx, err)
	}
	return data, ""
}

func localDockerInventoryClient(ctx context.Context, socket, containerID string) (*http.Client, string) {
	if !filepath.IsAbs(socket) || !inventoryDockerID.MatchString(containerID) {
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
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client, ""
}

func observeDockerDPKG(ctx context.Context, client *http.Client, id string) ([]byte, error) {
	if err := runningDockerInventoryContainer(ctx, client, id, dpkgStatusPath); err != nil {
		return nil, err
	}
	first, err := readDockerInventoryFile(ctx, client, id, dpkgStatusPath, inventoryDPKGBytes)
	if err != nil {
		return nil, err
	}
	second, err := readDockerInventoryFile(ctx, client, id, dpkgStatusPath, inventoryDPKGBytes)
	if err != nil {
		return nil, err
	}
	if len(first) == 0 || !bytes.Equal(first, second) {
		return nil, errors.New("container package database empty or changed during observation")
	}
	if err := runningDockerInventoryContainer(ctx, client, id, dpkgStatusPath); err != nil {
		return nil, err
	}
	return second, nil
}

func runningDockerInventoryContainer(ctx context.Context, client *http.Client, id string, packagePaths ...string) error {
	filter := url.Values{"all": {"0"}, "filters": {`{"id":["` + id + `"]}`}}
	rows, err := readDockerInventoryRows(ctx, client, filter)
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].ID != id || rows[0].State != "running" {
		return os.ErrNotExist
	}
	for _, mount := range rows[0].Mounts {
		if overlapsDockerInventoryPath(mount.Destination, packagePaths) {
			return os.ErrNotExist
		}
	}
	return nil
}

func overlapsDockerInventoryPath(mount string, files []string) bool {
	mount = path.Clean(mount)
	if !path.IsAbs(mount) || mount == "/" {
		return true
	}
	for _, file := range files {
		if mount == file || strings.HasPrefix(file, mount+"/") || strings.HasPrefix(mount, file+"/") {
			return true
		}
	}
	return false
}

func readDockerInventoryFile(ctx context.Context, client *http.Client, id, filename string, limit int64) ([]byte, error) {
	query := url.Values{"path": {filename}}
	endpoint := "http://docker/containers/" + id + "/archive?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return dockerInventoryArchive(resp.Body, path.Base(filename), limit)
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, os.ErrPermission
	case http.StatusNotFound:
		return nil, os.ErrNotExist
	default:
		return nil, errors.New("docker package manifest unavailable")
	}
}

func dockerInventoryArchive(body io.Reader, filename string, limit int64) ([]byte, error) {
	// Read through tar metadata with an overall bound. The single regular file
	// is the only entry whose contents can contribute to package observations.
	bounded := &io.LimitedReader{R: body, N: limit + 8192}
	tarReader := tar.NewReader(bounded)
	header, err := tarReader.Next()
	if err != nil {
		return nil, err
	}
	if header.Name != filename || header.Typeflag != tar.TypeReg {
		return nil, errors.New("unexpected package metadata archive")
	}
	if header.Size < 0 || header.Size > limit {
		return nil, errInventoryDockerLimit
	}
	data, err := io.ReadAll(tarReader)
	if err != nil || int64(len(data)) != header.Size {
		return nil, errors.New("incomplete package metadata archive")
	}
	if _, err = tarReader.Next(); err != io.EOF || bounded.N == 0 {
		return nil, errors.New("unexpected entries in package metadata archive")
	}
	return data, nil
}
