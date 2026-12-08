//go:build darwin || linux

package remote

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/you/aiceberg_agent/internal/common/config"
)

func TestAgentlessHubOnlyAdvertisesSSHWithPrivateProfile(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "profiles.json")
	link := filepath.Join(dir, "profiles-link.json")
	if err := os.Symlink(profile, link); err != nil {
		t.Fatal(err)
	}
	query := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query <- r.URL.Query().Get("ssh_capability")
		_, _ = w.Write([]byte(`{"status":"ok","count":0,"jobs":[]}`))
	}))
	defer server.Close()
	client := NewAgentlessHubClient(agentlessIdentityTestConfig(server.URL))
	for _, tc := range []struct {
		name string
		path string
		size int
		mode os.FileMode
		want string
	}{
		{"missing", profile, 0, 0, ""},
		{"shared", profile, 16, 0o640, ""},
		{"symlink", link, 16, 0o600, ""},
		{"oversize", profile, config.MaxSSHProfileBytes + 1, 0o600, ""},
		{"private", profile, 16, 0o600, "ssh-probe-v1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.size > 0 {
				if err := os.WriteFile(profile, make([]byte, tc.size), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(profile, tc.mode); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("AICEBERG_SSH_PROBE_PROFILES_FILE", tc.path)
			if _, err := client.FetchJobs(context.Background(), 1, true, 60); err != nil {
				t.Fatal(err)
			}
			if got := <-query; got != tc.want {
				t.Fatalf("SSH capability = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAgentlessHubAdvertisesIPMIVCenterAndTelnetWhenReady(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "profiles.json")
	tool := filepath.Join(dir, "ipmitool")
	t.Setenv("AICEBERG_IPMI_PROFILES_FILE", profile)
	t.Setenv("AICEBERG_IPMITOOL_PATH", tool)
	t.Setenv("AICEBERG_VCENTER_PROFILES_FILE", profile)
	t.Setenv("AICEBERG_TELNET_TARGETS_FILE", profile)
	query := make(chan url.Values, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query <- r.URL.Query()
		_, _ = w.Write([]byte(`{"status":"ok","count":0,"jobs":[]}`))
	}))
	defer server.Close()
	client := NewAgentlessHubClient(agentlessIdentityTestConfig(server.URL))
	check := func(ipmi, vcenter, telnet string) {
		t.Helper()
		if _, err := client.FetchJobs(context.Background(), 1, true, 60); err != nil {
			t.Fatal(err)
		}
		got := <-query
		for key, want := range map[string]string{"ipmi_capability": ipmi, "vcenter_capability": vcenter, "telnet_probe_capability": telnet} {
			if value := got.Get(key); value != want {
				t.Errorf("%s = %q, want %q", key, value, want)
			}
		}
	}
	check("", "", "")
	if err := os.WriteFile(profile, []byte(`{"profiles":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	check("", "vcenter-v1", "telnet-probe-v1")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nexit 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("", "vcenter-v1", "telnet-probe-v1")
	if err := os.Chmod(tool, 0o700); err != nil {
		t.Fatal(err)
	}
	check("ipmi-v1", "vcenter-v1", "telnet-probe-v1")
	if err := os.Chmod(profile, 0o640); err != nil {
		t.Fatal(err)
	}
	check("", "", "")
}

func TestAgentlessHubOnlyAdvertisesSQLWithReadablePrivateProfiles(t *testing.T) {
	dir := t.TempDir()
	pg := filepath.Join(dir, "postgres.json")
	mysql := filepath.Join(dir, "mysql.json")
	t.Setenv("AICEBERG_POSTGRES_PROFILES_FILE", pg)
	t.Setenv("AICEBERG_MYSQL_PROBE_PROFILES_FILE", mysql)
	query := make(chan url.Values, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query <- r.URL.Query()
		_, _ = w.Write([]byte(`{"status":"ok","count":0,"jobs":[]}`))
	}))
	defer server.Close()
	client := NewAgentlessHubClient(agentlessIdentityTestConfig(server.URL))
	check := func(pgCapability, mysqlCapability string) {
		t.Helper()
		if _, err := client.FetchJobs(t.Context(), 1, true, 60); err != nil {
			t.Fatal(err)
		}
		got := <-query
		if pg, mysql := got.Get("postgresql_capability"), got.Get("mysql_probe_capability"); pg != pgCapability || mysql != mysqlCapability {
			t.Fatalf("capabilities PostgreSQL=%q MySQL=%q, want %q and %q", pg, mysql, pgCapability, mysqlCapability)
		}
	}
	check("", "")
	if err := os.WriteFile(pg, []byte(`{"profiles":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mysql, []byte(`{"profiles":[]}`), 0o640); err != nil {
		t.Fatal(err)
	}
	check("postgresql-v1", "")
	if err := os.Chmod(mysql, 0o600); err != nil {
		t.Fatal(err)
	}
	check("postgresql-v1", "mysql-probe-v1")
	if err := os.WriteFile(pg, make([]byte, config.MaxSQLProbeProfileBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	check("", "mysql-probe-v1")
}

func TestAgentlessHubOnlyAdvertisesHTTPAuthWithReadablePrivateProfiles(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "http.json")
	t.Setenv("AICEBERG_HTTP_PROBE_PROFILES_FILE", profile)
	query := make(chan url.Values, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query <- r.URL.Query()
		_, _ = w.Write([]byte(`{"status":"ok","count":0,"jobs":[]}`))
	}))
	defer server.Close()
	client := NewAgentlessHubClient(agentlessIdentityTestConfig(server.URL))
	check := func(want string) {
		t.Helper()
		if _, err := client.FetchJobs(t.Context(), 1, true, 60); err != nil {
			t.Fatal(err)
		}
		got := <-query
		if auth := got.Get("http_probe_auth_capability"); auth != want {
			t.Fatalf("HTTP authentication capability = %q, want %q", auth, want)
		}
		if got.Get("probe_capability") != "openmetrics-v1" || got.Get("jolokia_capability") != "jolokia-v1" {
			t.Fatal("public HTTP collectors lost capability")
		}
	}
	check("")
	if err := os.WriteFile(profile, []byte(`{"profiles":[]}`), 0o640); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := os.Chmod(profile, 0o600); err != nil {
		t.Fatal(err)
	}
	check("http-probe-auth-v1")
	if err := os.Truncate(profile, config.MaxHTTPProbeProfileBytes+1); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := os.WriteFile(profile, []byte(`{"profiles":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "http-link.json")
	if err := os.Symlink(profile, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AICEBERG_HTTP_PROBE_PROFILES_FILE", link)
	check("")
	t.Setenv("AICEBERG_HTTP_PROBE_PROFILES_FILE", profile)
	check("http-probe-auth-v1")
}
