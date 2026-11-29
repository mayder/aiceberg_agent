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
	rpmPrimaryPath       = "/usr/lib/sysimage/rpm"
	rpmLegacyPath        = "/var/lib/rpm"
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
	if err := runningDockerInventoryContainer(ctx, client, containerID, rpmPrimaryPath, rpmLegacyPath); err != nil {
		return ContainerRPMDatabase{}, dockerInventoryReason(ctx, err)
	}
	snapshot, err := readStableContainerRPM(func(path string, limit int64) ([]byte, error) {
		return readDockerInventoryFile(ctx, client, containerID, "/"+path, limit)
	})
	if err == nil {
		err = runningDockerInventoryContainer(ctx, client, containerID, rpmPrimaryPath, rpmLegacyPath)
	}
	if err != nil {
		return ContainerRPMDatabase{}, dockerInventoryReason(ctx, err)
	}
	return snapshot, ""
}

type readContainerInventoryFile func(string, int64) ([]byte, error)

func readStableContainerRPM(read readContainerInventoryFile) (ContainerRPMDatabase, error) {
	path := rpmPrimaryPath[1:] + "/" + containerRPMName
	main, err := read(path, containerRPMDBLimit)
	if errors.Is(err, os.ErrNotExist) {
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
	return ContainerRPMDatabase{Main: main, WAL: wal}, nil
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
