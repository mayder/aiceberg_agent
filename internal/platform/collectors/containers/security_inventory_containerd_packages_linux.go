package containers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	containerdDPKGPrefix = "containerd-dpkg."
	containerdRPMPrefix  = "containerd-rpm."
)

var errContainerdTaskChanged = errors.New("containerd task or package database changed during observation")

// ContainerdDPKGInstance identifies an individual task only within its local namespace.
func ContainerdDPKGInstance(namespace, id string) (string, bool) {
	return containerdPackageInstance(namespace, id, containerdDPKGPrefix)
}

func ContainerdRPMInstance(namespace, id string) (string, bool) {
	return containerdPackageInstance(namespace, id, containerdRPMPrefix)
}

func containerdPackageInstance(namespace, id, prefix string) (string, bool) {
	if !containerdInventoryNamespace.MatchString(namespace) || !containerdInventoryID.MatchString(id) {
		return "", false
	}
	digest := sha256.Sum256([]byte(namespace + "\x00" + id))
	return prefix + base64.RawURLEncoding.EncodeToString(digest[:]), true
}

func IsContainerdDPKGInstance(instance string) bool {
	return isContainerdPackageInstance(instance, containerdDPKGPrefix)
}

func IsContainerdRPMInstance(instance string) bool {
	return isContainerdPackageInstance(instance, containerdRPMPrefix)
}

func isContainerdPackageInstance(instance, prefix string) bool {
	digest, ok := strings.CutPrefix(instance, prefix)
	if !ok || len(digest) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.Strict().DecodeString(digest)
	return err == nil
}

// ObserveContainerdDPKG reads the dpkg database from one running authorized
// task. It does not execute anything in the task or mount its filesystem.
func ObserveContainerdDPKG(ctx context.Context, binary, socket, namespace, instance string) ([]byte, string) {
	if !IsContainerdDPKGInstance(instance) {
		return nil, "unsupported"
	}
	run, reason := localInventoryCtr(ctx, binary, socket, namespace)
	if reason != "" {
		return nil, reason
	}
	data, err := observeContainerdPackage(run, namespace, instance, containerdDPKGPrefix, readContainerdTaskDPKG)
	if reason := containerdPackageReason(ctx, err); reason != "" {
		return nil, reason
	}
	return data, ""
}

func ObserveContainerdRPM(ctx context.Context, binary, socket, namespace, instance string) (ContainerRPMDatabase, string) {
	if !IsContainerdRPMInstance(instance) {
		return ContainerRPMDatabase{}, "unsupported"
	}
	run, reason := localInventoryCtr(ctx, binary, socket, namespace)
	if reason != "" {
		return ContainerRPMDatabase{}, reason
	}
	data, err := observeContainerdPackage(run, namespace, instance, containerdRPMPrefix, readContainerdTaskRPM)
	if reason := containerdPackageReason(ctx, err); reason != "" {
		return ContainerRPMDatabase{}, reason
	}
	return data, ""
}

func containerdPackageReason(ctx context.Context, err error) string {
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		return ""
	}
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EXDEV) || errors.Is(err, unix.ELOOP) {
		return "unsupported"
	}
	return containerdInventoryReason(ctx, err)
}

type containerdTask struct {
	id  string
	pid int
}

func runningInventoryTask(run inventoryCtr, namespace, instance, prefix string) (containerdTask, error) {
	tasks, err := inventoryCtrRows(run, []string{"TASK", "PID", "STATUS"}, "tasks", "list")
	if err != nil {
		return containerdTask{}, err
	}
	for id, row := range tasks {
		key, _ := containerdPackageInstance(namespace, id, prefix)
		if key != instance {
			continue
		}
		if strings.ToUpper(row[2]) != "RUNNING" {
			break
		}
		pid, err := strconv.Atoi(row[1])
		if err != nil || pid < 2 {
			return containerdTask{}, errContainerdTaskChanged
		}
		return containerdTask{id, pid}, nil
	}
	return containerdTask{}, os.ErrNotExist
}

func observeContainerdPackage[T any](run inventoryCtr, namespace, instance, prefix string, read func(containerdTask, func() error) (T, error)) (T, error) {
	task, err := runningInventoryTask(run, namespace, instance, prefix)
	if err != nil {
		var zero T
		return zero, err
	}
	return read(task, func() error {
		current, err := runningInventoryTask(run, namespace, instance, prefix)
		if err != nil {
			return err
		}
		if current != task {
			return errContainerdTaskChanged
		}
		return nil
	})
}

func readContainerdTaskDPKG(task containerdTask, verifyTask func() error) ([]byte, error) {
	return readContainerdTaskPackage(task, verifyTask, func(read readContainerInventoryFile) ([]byte, error) {
		path := "var/lib/dpkg/status"
		first, err := read(path, inventoryDPKGBytes)
		if err != nil {
			return nil, err
		}
		second, err := read(path, inventoryDPKGBytes)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(first, second) {
			return nil, errContainerdTaskChanged
		}
		return second, nil
	})
}

func readContainerdTaskRPM(task containerdTask, verifyTask func() error) (ContainerRPMDatabase, error) {
	return readContainerdTaskPackage(task, verifyTask, readStableContainerRPM)
}

func readContainerdTaskPackage[T any](task containerdTask, verifyTask func() error, observe func(readContainerInventoryFile) (T, error)) (T, error) {
	var zero T
	proc, err := unix.Open("/proc/"+strconv.Itoa(task.pid), unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return zero, err
	}
	defer unix.Close(proc)
	root, err := inventoryTaskRoot(proc, task.id)
	if err != nil {
		return zero, err
	}
	defer unix.Close(root)
	if err := verifyTask(); err != nil {
		return zero, err
	}
	result, err := observe(func(path string, limit int64) ([]byte, error) {
		return readInventoryRootFile(root, path, limit)
	})
	if err != nil {
		return zero, err
	}
	after, err := inventoryTaskRoot(proc, task.id)
	if err != nil {
		return zero, err
	}
	defer unix.Close(after)
	if same, err := sameRoot(root, after); err != nil || !same {
		return zero, errors.Join(errContainerdTaskChanged, err)
	}
	if err := verifyTask(); err != nil {
		return zero, err
	}
	return result, nil
}

func inventoryTaskRoot(proc int, id string) (int, error) {
	groupFD, err := unix.Openat(proc, "cgroup", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	group := os.NewFile(uintptr(groupFD), "task cgroup")
	defer group.Close()
	record, err := io.ReadAll(io.LimitReader(group, 8193))
	if err != nil {
		return -1, err
	}
	if len(record) > 8192 || !containerdTaskCgroup(string(record), id) {
		return -1, os.ErrNotExist
	}
	root, err := unix.Openat(proc, "root", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	host, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err == nil {
		defer unix.Close(host)
		var same bool
		same, err = sameRoot(root, host)
		if same {
			err = os.ErrNotExist
		}
	}
	if err != nil {
		unix.Close(root)
		return -1, err
	}
	return root, nil
}

func containerdTaskCgroup(record, id string) bool {
	for line := range strings.SplitSeq(record, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 || !strings.HasPrefix(parts[2], "/") {
			continue
		}
		segment := parts[2][strings.LastIndexByte(parts[2], '/')+1:]
		if segment == id || segment == "cri-containerd-"+id+".scope" {
			return true
		}
		if segment == "docker-"+id+".scope" && inventoryDockerID.MatchString(id) {
			return true
		}
	}
	return false
}

func sameRoot(left, right int) (bool, error) {
	var before, after unix.Stat_t
	if err := unix.Fstat(left, &before); err != nil {
		return false, err
	}
	if err := unix.Fstat(right, &after); err != nil {
		return false, err
	}
	return before.Dev == after.Dev && before.Ino == after.Ino, nil
}

func readInventoryRootFile(root int, path string, limit int64) ([]byte, error) {
	fileFD, err := unix.Openat2(root, path, &unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		return nil, err
	}
	defer unix.Close(fileFD)
	var stat unix.Stat_t
	if err := unix.Fstat(fileFD, &stat); err != nil {
		return nil, err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, errors.New("container package metadata is not a regular file")
	}
	if stat.Size > limit {
		return nil, errContainerdInventoryLimit
	}
	file, err := os.Open("/proc/self/fd/" + strconv.Itoa(fileFD))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errContainerdInventoryLimit
	}
	return data, nil
}
