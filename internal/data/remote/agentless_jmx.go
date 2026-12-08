package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/data/local/safefile"
)

const jmxJavaMinimumVersion = 17
const jmxJavaVersionTimeout = 2 * time.Second

var jmxJavaVersion = regexp.MustCompile(`(?m)^(?:openjdk|java) version "([0-9]+)(?:[."+-])`)

type jmxJavaReadiness struct {
	mu         sync.Mutex
	path       string
	info       os.FileInfo
	validUntil time.Time
	ready      bool
}

func (c *AgentlessHubClient) jmxProbeReady(ctx context.Context) bool {
	settings, ok := config.AgentlessJMXSettings()
	if !ok {
		return false
	}
	// The collector rechecks the file and validates the profile for each job.
	if safefile.CheckPrivate(settings.Profiles, config.MaxJMXProfileBytes) != nil {
		return false
	}
	worker, err := safefile.ReadPrivate(settings.JAR, config.MaxJMXWorkerJARBytes)
	return err == nil && len(worker) > 0 && sha256.Sum256(worker) == settings.Digest &&
		c.jmxJava.check(ctx, settings.Java)
}

func (j *jmxJavaReadiness) check(ctx context.Context, path string) bool {
	if _, err := exec.LookPath(path); err != nil || !j.mu.TryLock() {
		return false
	}
	defer j.mu.Unlock()
	info, err := os.Stat(path)
	if err != nil || ctx.Err() != nil {
		return false
	}
	now := time.Now()
	if j.path == path && j.info != nil && os.SameFile(j.info, info) &&
		j.info.ModTime().Equal(info.ModTime()) && j.info.Size() == info.Size() && now.Before(j.validUntil) {
		return j.ready
	}
	ready, completed := readJMXJavaVersion(ctx, path)
	if !completed || ctx.Err() != nil {
		return false
	}
	j.path, j.info, j.ready, j.validUntil = path, info, ready, now.Add(15*time.Second)
	if ready {
		j.validUntil = now.Add(5 * time.Minute)
	}
	return ready
}

func readJMXJavaVersion(parent context.Context, java string) (ready, completed bool) {
	ctx, cancel := context.WithTimeout(parent, jmxJavaVersionTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, java, "-version")
	command.Env = []string{}
	command.WaitDelay = 100 * time.Millisecond
	output := &jmxVersionBuffer{}
	command.Stderr = output
	err := command.Run()
	if ctx.Err() != nil {
		return false, false
	}
	if err != nil {
		return false, false
	}
	match := jmxJavaVersion.FindSubmatch(output.data.Bytes())
	if len(match) != 2 {
		return false, true
	}
	major, err := strconv.Atoi(string(match[1]))
	return err == nil && major >= jmxJavaMinimumVersion, true
}

type jmxVersionBuffer struct {
	data bytes.Buffer
}

func (b *jmxVersionBuffer) Write(p []byte) (int, error) {
	if len(p) > 4096-b.data.Len() {
		return 0, errors.New("jmx_java_version_output_limit")
	}
	return b.data.Write(p)
}
