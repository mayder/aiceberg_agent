package packageinventory

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	"github.com/you/aiceberg_agent/internal/platform/collectors/containers"
	"golang.org/x/sys/unix"
)

const (
	containerdInventorySocketDir = "/run/aiceberg-containerd-inventory"
	containerdInventorySocket    = containerdInventorySocketDir + "/capture.sock"
	containerdInventoryRoute     = "/v1/inventory/"
	containerdInventoryReplySize = securityinventory.MaxPages * securityinventory.MaxPageBytes
	containerdInventoryTimeout   = rpmTimeBudget + 3*time.Second
	maxContainerdInventoryTasks  = 16
)

// CaptureContainerdPackages selects the local operator's optional, restricted socket.
func CaptureContainerdPackages(ctx context.Context, cfg config.Config, instance string) (securityinventory.Capture, error) {
	if strings.TrimSpace(os.Getenv("AICEBERG_AGENT_CONTAINERD_INVENTORY_SOCKET_ENABLED")) == "true" {
		capture, err := captureLinuxContainer(ctx, instance, containerdInventoryTimeout, func(ctx context.Context) ([]securityinventory.Item, string) {
			return readContainerdInventorySocket(ctx, containerdInventorySocket, instance)
		})
		return withoutHostDistribution(capture), err
	}
	return captureContainerdPackagesDirect(ctx, cfg, instance)
}

func captureContainerdPackagesDirect(ctx context.Context, cfg config.Config, instance string) (securityinventory.Capture, error) {
	if containers.IsContainerdDPKGInstance(instance) {
		return CaptureLinuxContainerdDPKG(ctx, cfg, instance)
	}
	return CaptureLinuxContainerdRPM(ctx, cfg, instance)
}

type ContainerdInventoryTask struct {
	Task      string `json:"task"`
	Ecosystem string `json:"ecosystem"`
}

// ContainerdInventoryHandler preserves the single-task service configuration.
func ContainerdInventoryHandler(cfg config.Config, task, ecosystem string) (http.Handler, error) {
	return ContainerdInventoryHandlerForTasks(cfg, []ContainerdInventoryTask{{Task: task, Ecosystem: ecosystem}})
}

// ContainerdInventoryHandlerForTasks accepts only instances explicitly bound to this local service.
func ContainerdInventoryHandlerForTasks(cfg config.Config, tasks []ContainerdInventoryTask) (http.Handler, error) {
	if len(tasks) == 0 || len(tasks) > maxContainerdInventoryTasks {
		return nil, errors.New("invalid number of containerd inventory tasks")
	}
	routes := make(map[string]string, len(tasks))
	for _, task := range tasks {
		instance, ok := containerdInventoryTaskInstance(cfg.ContainerContainerdNamespace, task)
		if !ok {
			return nil, errors.New("invalid containerd inventory task or ecosystem")
		}
		path := containerdInventoryRoute + instance
		if _, exists := routes[path]; exists {
			return nil, errors.New("duplicate containerd inventory task")
		}
		routes[path] = instance
	}
	return containerdInventoryHandler(routes, func(ctx context.Context, instance string) (securityinventory.Capture, error) {
		return captureContainerdPackagesDirect(ctx, cfg, instance)
	}), nil
}

func containerdInventoryTaskInstance(namespace string, task ContainerdInventoryTask) (string, bool) {
	switch task.Ecosystem {
	case "dpkg":
		return containers.ContainerdDPKGInstance(namespace, task.Task)
	case "rpm":
		return containers.ContainerdRPMInstance(namespace, task.Task)
	default:
		return "", false
	}
}

func containerdInventoryHandler(routes map[string]string, capture func(context.Context, string) (securityinventory.Capture, error)) http.Handler {
	var active sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		instance, allowed := routes[r.URL.EscapedPath()]
		if r.Method != http.MethodGet || !allowed ||
			r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !active.TryLock() {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		defer active.Unlock()
		observation, err := capture(r.Context(), instance)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		data, err := json.Marshal(observation)
		if err != nil || len(data) > containerdInventoryReplySize {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	})
}

func readContainerdInventorySocket(ctx context.Context, path, instance string) ([]securityinventory.Item, string) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost"+containerdInventoryRoute+instance, nil)
	if err != nil {
		return nil, "collector_error"
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialContainerdInventorySocket(ctx, path)
		},
	}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	reply, err := client.Do(request)
	if err != nil {
		return nil, coverageReason(ctx, err)
	}
	defer reply.Body.Close()
	switch reply.StatusCode {
	case http.StatusRequestEntityTooLarge:
		return nil, "truncated"
	case http.StatusForbidden:
		return nil, "permission_denied"
	case http.StatusOK:
	default:
		return nil, "collector_error"
	}

	data, err := io.ReadAll(io.LimitReader(reply.Body, containerdInventoryReplySize+1))
	if err != nil {
		return nil, coverageReason(ctx, err)
	}
	if len(data) > containerdInventoryReplySize {
		return nil, "truncated"
	}
	var observation securityinventory.Capture
	if err := json.Unmarshal(data, &observation); err != nil || observation.Surface.Instance != instance ||
		observation.Surface.Source != "container_inventory" || !validContainerdInventoryReply(observation) {
		return nil, "collector_error"
	}
	return observation.Items, observation.Reason
}

func validContainerdInventoryReply(capture securityinventory.Capture) bool {
	ecosystem := "rpm"
	if containers.IsContainerdDPKGInstance(capture.Surface.Instance) {
		ecosystem = "dpkg"
	}
	if len(capture.Items) > securityinventory.MaxPageItems*securityinventory.MaxPages {
		return false
	}
	for _, item := range capture.Items {
		if item.Ecosystem != ecosystem || !item.ValidForBaseline() {
			return false
		}
	}
	switch capture.Coverage {
	case "complete":
		return capture.Reason == ""
	case "unavailable":
		return len(capture.Items) == 0 && validContainerdInventoryReason(capture.Reason)
	case "partial":
		return len(capture.Items) != 0 && validContainerdInventoryReason(capture.Reason)
	default:
		return false
	}
}

func validContainerdInventoryReason(reason string) bool {
	switch reason {
	case "collector_error", "disabled_by_policy", "permission_denied", "timed_out", "truncated", "unsupported":
		return true
	default:
		return false
	}
}

func dialContainerdInventorySocket(ctx context.Context, path string) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	if !unixInventoryPeerIs(conn.(*net.UnixConn), 0) {
		_ = conn.Close()
		return nil, os.ErrPermission
	}
	return conn, nil
}

// ListenContainerdInventory exposes the helper only to the service account.
func ListenContainerdInventory(uid uint32) (net.Listener, error) {
	if os.Geteuid() != 0 {
		return nil, os.ErrPermission
	}
	if err := checkSnapshotDirectory(containerdInventorySocketDir, 0); err != nil {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: containerdInventorySocket, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(containerdInventorySocket, 0660); err != nil {
		_ = listener.Close()
		return nil, err
	}
	return containerdInventoryListener{listener, uid}, nil
}

type containerdInventoryListener struct {
	*net.UnixListener
	uid uint32
}

func (l containerdInventoryListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}
		if unixInventoryPeerIs(conn, l.uid) {
			return conn, nil
		}
		_ = conn.Close()
	}
}

func unixInventoryPeerIs(conn *net.UnixConn, uid uint32) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var allowed bool
	err = raw.Control(func(fd uintptr) {
		credentials, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		allowed = err == nil && credentials.Uid == uid
	})
	return err == nil && allowed
}
