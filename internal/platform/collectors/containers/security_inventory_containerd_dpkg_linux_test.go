package containers

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestNativeContainerdRPMDatabase(t *testing.T) {
	socket := os.Getenv("AICEBERG_TEST_CONTAINERD_RPM_SOCKET")
	namespace := os.Getenv("AICEBERG_TEST_CONTAINERD_RPM_NAMESPACE")
	id := os.Getenv("AICEBERG_TEST_CONTAINERD_RPM_TASK")
	want := os.Getenv("AICEBERG_TEST_CONTAINERD_RPM_SHA256")
	if socket == "" || namespace == "" || id == "" || want == "" {
		t.Skip("requires an authorized containerd task and an expected SQLite RPM database digest")
	}
	instance, ok := ContainerdRPMInstance(namespace, id)
	if !ok {
		t.Fatal("invalid task identity")
	}
	db, reason := ObserveContainerdRPM(t.Context(), "ctr", socket, namespace, instance)
	if reason != "" {
		t.Fatalf("RPM database could not be observed: %s", reason)
	}
	digest := sha256.Sum256(db.Main)
	if hex.EncodeToString(digest[:]) != want || len(db.WAL) != 0 {
		t.Fatal("snapshot does not match the expected standalone RPM database")
	}
	t.Logf("observed %d SQLite RPM database bytes with the expected SHA-256", len(db.Main))
}

func TestContainerdDPKGSelectsOneRunningTaskAndRechecksPID(t *testing.T) {
	instance, ok := ContainerdDPKGInstance("workloads", "target")
	otherNamespace, _ := ContainerdDPKGInstance("other", "target")
	if !ok || !IsContainerdDPKGInstance(instance) || instance == otherNamespace {
		t.Fatalf("invalid task identity %q", instance)
	}
	var calls int
	run := func(args ...string) ([]byte, error) {
		if strings.Join(args, " ") != "tasks list" {
			t.Fatalf("unexpected invocation: %q", args)
		}
		calls++
		if calls == 1 {
			return []byte("TASK PID STATUS\nother 10 RUNNING\ntarget 20 RUNNING\n"), nil
		}
		return []byte("TASK PID STATUS\nother 10 RUNNING\ntarget 30 RUNNING\n"), nil
	}
	data, err := observeContainerdPackage(run, "workloads", instance, containerdDPKGPrefix, func(task containerdTask, verify func() error) ([]byte, error) {
		if task.id != "target" || task.pid != 20 {
			t.Fatalf("unexpected task: %+v", task)
		}
		return nil, verify()
	})
	if data != nil || !errors.Is(err, errContainerdTaskChanged) || calls != 2 {
		t.Fatalf("incorrect observation after a PID change: %v, calls %d", err, calls)
	}

	run = func(...string) ([]byte, error) {
		return []byte("TASK PID STATUS\nother 10 RUNNING\ntarget 20 STOPPED\n"), nil
	}
	_, err = observeContainerdPackage(run, "workloads", instance, containerdDPKGPrefix, func(containerdTask, func() error) ([]byte, error) {
		t.Fatal("opened a stopped task")
		return nil, nil
	})
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected stopped task result: %v", err)
	}
}

func TestContainerdDPKGTaskCgroupRequiresExactLeaf(t *testing.T) {
	for cgroup, want := range map[string]bool{
		"0::/workloads/target":                           true,
		"0::/kubepods.slice/cri-containerd-target.scope": true,
		"4:memory:/workloads/other\n2:cpu:/target":       true,
		"0::/workloads/target-other":                     false,
		"0::/workloads/target/other":                     false,
		"0::/system.slice/docker-target.scope":           false,
		"0::/system.slice/containerd.service":            false,
		"0::/":                                           false,
	} {
		if got := containerdTaskCgroup(cgroup, "target"); got != want {
			t.Errorf("containerdTaskCgroup(%q) = %t, want %t", cgroup, got, want)
		}
	}
}

func TestContainerdTaskCgroupAcceptsOnlyFullDockerSystemdScope(t *testing.T) {
	id := strings.Repeat("a", 64)
	scope := "0::/system.slice/docker-" + id + ".scope"
	if !containerdTaskCgroup(scope, id) {
		t.Fatal("the Docker systemd cgroup must match the full container ID")
	}
	if containerdTaskCgroup(scope, strings.Repeat("b", 64)) || containerdTaskCgroup(scope+"/child", id) {
		t.Fatal("a different container or a parent cgroup must not match")
	}
}

func TestContainerdDPKGReadsOnlyARegularFileInsideTaskRoot(t *testing.T) {
	rootDir := t.TempDir()
	path := filepath.Join(rootDir, "var/lib/dpkg/status")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := unix.Open(rootDir, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(root)
	got, err := readInventoryRootFile(root, "var/lib/dpkg/status", inventoryDPKGBytes)
	if errors.Is(err, unix.ENOSYS) {
		t.Skip("openat2 is unavailable")
	}
	if err != nil || string(got) != "fixture" {
		t.Fatalf("failed to read the fixed package database: %q, %v", got, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "outside-status"), path); err != nil {
		t.Fatal(err)
	}
	if got, err := readInventoryRootFile(root, "var/lib/dpkg/status", inventoryDPKGBytes); len(got) != 0 || !errors.Is(err, unix.ELOOP) {
		t.Fatalf("symbolic link was not refused: %d bytes, %v", len(got), err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := readInventoryRootFile(root, "var/lib/dpkg/status", inventoryDPKGBytes); len(got) != 0 || err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("named pipe was not refused: %d bytes, %v", len(got), err)
	}
}
