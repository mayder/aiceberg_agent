package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/user"
	"strconv"
	"strings"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/platform/collectors/packageinventory"
)

func main() {
	if len(os.Args) != 1 {
		log.Fatal("the containerd inventory helper accepts no arguments")
	}
	account, err := user.Lookup("aiceberg_agent")
	if err != nil {
		log.Fatal(err)
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil || uid == 0 {
		log.Fatal("the containerd inventory service account must be unprivileged")
	}
	cfg := config.Config{
		ContainerContainerdNamespace: os.Getenv("AICEBERG_CONTAINERD_INVENTORY_NAMESPACE"),
		ContainerContainerdSocket:    "/run/containerd/containerd.sock",
		ContainerCtrPath:             "/usr/bin/ctr",
	}
	handler, err := configuredInventoryHandler(cfg)
	if err != nil {
		log.Fatal(err)
	}
	listener, err := packageinventory.ListenContainerdInventory(uint32(uid))
	if err != nil {
		log.Fatal(err)
	}
	server := http.Server{
		Handler: handler, ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout: 3 * time.Second, IdleTimeout: 3 * time.Second,
		WriteTimeout: 20 * time.Second, MaxHeaderBytes: 8 << 10,
	}
	log.Fatal(server.Serve(listener))
}

func configuredInventoryHandler(cfg config.Config) (http.Handler, error) {
	task := os.Getenv("AICEBERG_CONTAINERD_INVENTORY_TASK")
	ecosystem := os.Getenv("AICEBERG_CONTAINERD_INVENTORY_ECOSYSTEM")
	raw, configured := os.LookupEnv("AICEBERG_CONTAINERD_INVENTORY_TASKS")
	if !configured {
		return packageinventory.ContainerdInventoryHandler(cfg, task, ecosystem)
	}
	if task != "" || ecosystem != "" {
		return nil, errors.New("use either the containerd inventory task list or the single-task configuration")
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	var tasks []packageinventory.ContainerdInventoryTask
	if d.Decode(&tasks) != nil || d.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid containerd inventory task list")
	}
	return packageinventory.ContainerdInventoryHandlerForTasks(cfg, tasks)
}
