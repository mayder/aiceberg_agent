package containers

import (
	"bytes"
	"context"
	"errors"
	"os"
)

const (
	dockerRPMPrefix      = "docker-rpm."
	containerRPMName     = "rpmdb.sqlite"
	containerRPMDBLimit  = 32 << 20
	containerRPMWALLimit = 8 << 20
	containerRPMCfgLimit = 1 << 20
	rpmPrimaryPath       = "/usr/lib/sysimage/rpm"
	rpmLegacyPath        = "/var/lib/rpm"
	rpmVendorMacros      = "/usr/lib/rpm/macros"
	rpmSystemMacros      = "/etc/rpm/macros"
)

var errContainerRPMChanged = errors.New("container RPM database changed during observation")

// ContainerRPMDatabase carries a stable private copy of a SQLite RPM database
// and any WAL needed to read committed packages.
type ContainerRPMDatabase struct {
	Main []byte
	WAL  []byte
}

func DockerRPMContainerID(instance string) (string, bool) {
	return dockerInventoryContainerID(instance, dockerRPMPrefix)
}

// ObserveDockerRPM reads fixed package metadata from one authorized Docker container.
func ObserveDockerRPM(ctx context.Context, socket, containerID string) (ContainerRPMDatabase, string) {
	client, reason := localDockerInventoryClient(ctx, socket, containerID)
	if reason != "" {
		return ContainerRPMDatabase{}, reason
	}
	defer client.CloseIdleConnections()
	protectedPaths := []string{rpmPrimaryPath, rpmLegacyPath, rpmVendorMacros, rpmSystemMacros}
	if err := runningDockerInventoryContainer(ctx, client, containerID, protectedPaths...); err != nil {
		return ContainerRPMDatabase{}, dockerInventoryReason(ctx, err)
	}
	snapshot, err := readStableContainerRPM(func(path string, limit int64) ([]byte, error) {
		return readDockerInventoryFile(ctx, client, containerID, "/"+path, limit)
	})
	if err == nil {
		err = runningDockerInventoryContainer(ctx, client, containerID, protectedPaths...)
	}
	if err != nil {
		return ContainerRPMDatabase{}, dockerInventoryReason(ctx, err)
	}
	return snapshot, ""
}

type readContainerInventoryFile func(string, int64) ([]byte, error)

func readStableContainerRPM(read readContainerInventoryFile) (ContainerRPMDatabase, error) {
	configuredPath, err := readContainerRPMPath(read)
	if err != nil {
		return ContainerRPMDatabase{}, err
	}
	path := configuredPath
	if path == "" {
		path = rpmPrimaryPath
	}
	path = path[1:] + "/" + containerRPMName
	main, err := read(path, containerRPMDBLimit)
	if configuredPath == "" && errors.Is(err, os.ErrNotExist) {
		path = rpmLegacyPath[1:] + "/" + containerRPMName
		main, err = read(path, containerRPMDBLimit)
	}
	if err != nil {
		return ContainerRPMDatabase{}, err
	}
	if !bytes.HasPrefix(main, []byte("SQLite format 3\x00")) || len(main) < 100 {
		return ContainerRPMDatabase{}, os.ErrNotExist
	}
	wal, err := readContainerRPMSidecar(read, path+"-wal", containerRPMWALLimit)
	if err != nil {
		return ContainerRPMDatabase{}, err
	}
	if err := verifyContainerRPM(read, path, main, wal); err != nil {
		return ContainerRPMDatabase{}, err
	}
	currentPath, err := readContainerRPMPath(read)
	if err != nil {
		return ContainerRPMDatabase{}, err
	}
	if currentPath != configuredPath {
		return ContainerRPMDatabase{}, errContainerRPMChanged
	}
	return ContainerRPMDatabase{Main: main, WAL: wal}, nil
}

func readContainerRPMPath(read readContainerInventoryFile) (string, error) {
	var path, backend string
	for _, file := range []string{rpmVendorMacros, rpmSystemMacros} {
		data, err := read(file[1:], containerRPMCfgLimit)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		readRPMMacroValues(data, &path, &backend)
	}
	if backend != "" && backend != "sqlite" {
		return "", os.ErrNotExist
	}
	// These standard macro forms map to the same two permitted locations.
	// Values from the image must never select another location or execute RPM macros.
	switch path {
	case "":
		return "", nil
	case rpmPrimaryPath, "%{_usr}/lib/sysimage/rpm", "%{_prefix}/lib/sysimage/rpm":
		return rpmPrimaryPath, nil
	case rpmLegacyPath, "%{_var}/lib/rpm":
		return rpmLegacyPath, nil
	default:
		return "", os.ErrNotExist
	}
}

func readRPMMacroValues(data []byte, path, backend *string) {
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		separator := bytes.IndexAny(line, " \t")
		if separator < 0 {
			continue
		}
		value := bytes.TrimSpace(line[separator:])
		switch string(line[:separator]) {
		case "%_dbpath":
			*path = string(value)
		case "%_db_backend":
			*backend = string(value)
		}
	}
}

func verifyContainerRPM(read readContainerInventoryFile, path string, main, wal []byte) error {
	// A rollback journal can carry the previous contents of pages in the main
	// file. Only use the snapshot after proving there is no active journal.
	journal, err := readContainerRPMSidecar(read, path+"-journal", 512)
	if err != nil {
		return err
	}
	if len(journal) != 0 {
		return errContainerRPMChanged
	}
	latest, err := read(path, containerRPMDBLimit)
	if err != nil {
		return err
	}
	if !bytes.Equal(main, latest) {
		return errContainerRPMChanged
	}
	latest, err = readContainerRPMSidecar(read, path+"-wal", containerRPMWALLimit)
	if err != nil {
		return err
	}
	if !bytes.Equal(wal, latest) {
		return errContainerRPMChanged
	}
	journal, err = readContainerRPMSidecar(read, path+"-journal", 512)
	if err == nil && len(journal) != 0 {
		return errContainerRPMChanged
	}
	return err
}

func readContainerRPMSidecar(read readContainerInventoryFile, path string, limit int64) ([]byte, error) {
	data, err := read(path, limit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}
