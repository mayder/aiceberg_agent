//go:build darwin || linux

package remote

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/you/aiceberg_agent/internal/common/config"
)

func TestAgentlessHubOnlyAdvertisesJMXWithLocalPrerequisites(t *testing.T) {
	dir := t.TempDir()
	java := filepath.Join(dir, "java")
	jar := filepath.Join(dir, "worker.jar")
	profiles := filepath.Join(dir, "profiles.json")
	worker := []byte("fixture worker")
	t.Setenv("AICEBERG_JMX_JAVA", java)
	t.Setenv("AICEBERG_JMX_WORKER_JAR", jar)
	t.Setenv("AICEBERG_JMX_WORKER_SHA256", fmt.Sprintf("%x", sha256.Sum256(worker)))
	t.Setenv("AICEBERG_JMX_PROBE_PROFILES_FILE", profiles)

	query := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query <- r.URL.Query().Get("jmx_probe_capability")
		_, _ = w.Write([]byte(`{"status":"ok","count":0,"jobs":[]}`))
	}))
	defer server.Close()
	client := NewAgentlessHubClient(agentlessIdentityTestConfig(server.URL))
	check := func(want string) {
		t.Helper()
		if _, err := client.FetchJobs(context.Background(), 1, true, 60); err != nil {
			t.Fatal(err)
		}
		if got := <-query; got != want {
			t.Fatalf("JMX capability %q, want %q", got, want)
		}
	}
	writeJMXFixture(t, profiles, []byte(`{"profiles":[]}`), 0o600)
	writeJMXFixture(t, jar, worker, 0o600)
	check("")
	writeJMXFixture(t, java, []byte("#!/bin/sh\nexit 1\n"), 0o600)
	check("")
	writeJMXFixture(t, java, []byte("#!/bin/sh\nexit 1\n"), 0o700)
	check("")
	writeJMXFixture(t, java, []byte("#!/bin/sh\nprintf '%s\\n' 'openjdk version \"11.0.25\"' >&2\n"), 0o700)
	check("")
	writeJMXFixture(t, java, []byte("#!/bin/sh\nprintf x >> \"$0.calls\"\nprintf '%s\\n' 'openjdk version \"17.0.1\"' >&2\n"), 0o700)
	check("jmx-probe-v1")
	jarLink := filepath.Join(dir, "worker-link.jar")
	if err := os.Symlink(jar, jarLink); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AICEBERG_JMX_WORKER_JAR", jarLink)
	check("")
	t.Setenv("AICEBERG_JMX_WORKER_JAR", jar)
	check("jmx-probe-v1")
	writeJMXFixture(t, jar, []byte("changed worker"), 0o600)
	check("")
	writeJMXFixture(t, jar, worker, 0o640)
	check("")
	writeJMXFixture(t, jar, worker, 0o600)
	writeJMXFixture(t, profiles, []byte(`{"profiles":[]}`), 0o640)
	check("")
	writeJMXFixture(t, profiles, make([]byte, config.MaxJMXProfileBytes+1), 0o600)
	check("")
	link := filepath.Join(dir, "profiles-link.json")
	if err := os.Symlink(profiles, link); err != nil {
		t.Fatal(err)
	}
	writeJMXFixture(t, profiles, []byte(`{"profiles":[]}`), 0o600)
	t.Setenv("AICEBERG_JMX_PROBE_PROFILES_FILE", link)
	check("")
	t.Setenv("AICEBERG_JMX_PROBE_PROFILES_FILE", profiles)
	check("jmx-probe-v1")
	if calls, err := os.ReadFile(java + ".calls"); err != nil || string(calls) != "x" {
		t.Fatal("JVM was invoked more than once for unchanged prerequisites")
	}
}

func writeJMXFixture(t *testing.T, path string, raw []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, raw, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestJMXJavaVersionTimeoutAllowsImmediateRetry(t *testing.T) {
	java := filepath.Join(t.TempDir(), "java")
	writeJMXFixture(t, java, []byte(`#!/bin/sh
if [ ! -e "$0.started" ]; then
    : > "$0.started"
    exec /bin/sleep 10
fi
printf '%s\n' 'openjdk version "17.0.1"' >&2
`), 0o700)
	var readiness jmxJavaReadiness
	if readiness.check(t.Context(), java) {
		t.Fatal("timed out version check was accepted")
	}
	if !readiness.check(t.Context(), java) {
		t.Fatal("timed out version check prevented an immediate retry")
	}
}

func TestJMXJavaVersionFailureAllowsImmediateRetry(t *testing.T) {
	java := filepath.Join(t.TempDir(), "java")
	writeJMXFixture(t, java, []byte(`#!/bin/sh
if [ ! -e "$0.started" ]; then
    : > "$0.started"
    exit 1
fi
printf '%s\n' 'openjdk version "17.0.1"' >&2
`), 0o700)
	var readiness jmxJavaReadiness
	if readiness.check(t.Context(), java) {
		t.Fatal("failed version check was accepted")
	}
	if !readiness.check(t.Context(), java) {
		t.Fatal("failed version check prevented an immediate retry")
	}
}
