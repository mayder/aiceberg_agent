//go:build windows

package remote

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestAgentlessHubAdvertisesSQLWithAnApprovedWindowsACL(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "sql.json")
	t.Setenv("AICEBERG_POSTGRES_PROFILES_FILE", profile)
	t.Setenv("AICEBERG_MYSQL_PROBE_PROFILES_FILE", profile)
	queries := make(chan url.Values, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries <- r.URL.Query()
		_, _ = w.Write([]byte(`{"status":"ok","count":0,"jobs":[]}`))
	}))
	defer server.Close()
	hub := NewAgentlessHubClient(agentlessIdentityTestConfig(server.URL))
	check := func(pg, mysql string) {
		t.Helper()
		if _, err := hub.FetchJobs(t.Context(), 1, true, 60); err != nil {
			t.Fatal(err)
		}
		query := <-queries
		if query.Get("postgresql_capability") != pg || query.Get("mysql_probe_capability") != mysql {
			t.Fatalf("unexpected SQL capabilities: PostgreSQL=%q MySQL=%q", query.Get("postgresql_capability"), query.Get("mysql_probe_capability"))
		}
	}
	check("", "")
	if err := os.WriteFile(profile, []byte(`{"profiles":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	setSQLProfileACL(t, profile, "")
	check("postgresql-v1", "mysql-probe-v1")
	setSQLProfileACL(t, profile, "(A;;FR;;;BU)")
	check("", "")
}

func setSQLProfileACL(t *testing.T, profile, additional string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	owner := user.User.Sid
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + owner.String() + ")" + additional)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	const flags windows.SECURITY_INFORMATION = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	if err := windows.SetNamedSecurityInfo(profile, windows.SE_FILE_OBJECT, flags, owner, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}
