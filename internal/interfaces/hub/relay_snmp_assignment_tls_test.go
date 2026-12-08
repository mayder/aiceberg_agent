package hub

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/relayprobe"
	"github.com/you/aiceberg_agent/internal/data/local/safefile"
)

func TestRelayPilotNativeTLSFixture(t *testing.T) {
	upstream := os.Getenv("AICEBERG_RELAY_PILOT_UPSTREAM")
	if upstream == "" {
		t.Skip("run the Runtime relay-pilot-wire test to supply the upstream")
	}
	cert := os.Getenv("AICEBERG_RELAY_PILOT_TLS_CERT")
	key := os.Getenv("AICEBERG_RELAY_PILOT_TLS_KEY")
	pemBytes, err := os.ReadFile(cert)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pemBytes) {
		t.Fatal("pilot fixture certificate could not be loaded")
	}
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
	}}
	t.Cleanup(client.CloseIdleConnections)
	listener := assignmentTestListener(t)
	cfg := config.Config{AgentMode: "hub", APIBaseURL: upstream, Agent: config.AgentCfg{Token: "current-token"}}
	server := newRelaySNMPAssignmentTLSServer(listener.Addr().String(), cfg, client)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		cancel()
	}()
	fmt.Fprintln(os.Stdout, "https://"+listener.Addr().String())
	settings := config.RelaySNMPAssignmentTLS{CertFile: cert, KeyFile: key}
	if err := serveRelaySNMPAssignmentTLS(ctx, server, listener, settings); !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
}

func TestHubAssignmentListenerStartsWithCertificateFilesAndShutsDown(t *testing.T) {
	cfg := config.Config{AgentMode: "hub", Agent: config.AgentCfg{Token: "fixture-hub-key"}}
	settings, roots := writeAssignmentTLSFixture(t)
	listener := assignmentTestListener(t)
	addr := listener.Addr().String()
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	server := newRelaySNMPAssignmentTLSServer(addr, cfg, &http.Client{})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- serveRelaySNMPAssignmentTLS(ctx, server, listener, settings) }()

	endpoint := "https://" + addr + relayprobe.AssignmentJobPath
	response, err := client.Post(endpoint, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized || response.TLS == nil {
		t.Fatalf("assignment endpoint returned %d without the expected TLS authentication gate", response.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("expected graceful shutdown, got %v", err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("listener did not shut down")
	}
	_ = listener.SetDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := listener.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("listener remains open after shutdown: %v", err)
	}
}

func TestHubAssignmentTLSRejectsExposedOrLinkedPrivateKey(t *testing.T) {
	settings, _ := writeAssignmentTLSFixture(t)
	if err := os.Chmod(settings.KeyFile, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRelayAssignmentIdentity(settings); !errors.Is(err, safefile.ErrInvalidFile) {
		t.Fatalf("group-readable TLS key accepted: %v", err)
	}
	if err := os.Chmod(settings.KeyFile, 0o600); err != nil {
		t.Fatal(err)
	}
	linked := settings
	linked.KeyFile = filepath.Join(t.TempDir(), "hub.key")
	if err := os.Symlink(settings.KeyFile, linked.KeyFile); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRelayAssignmentIdentity(linked); err == nil {
		t.Fatal("linked TLS private key accepted")
	}
	if _, err := loadRelayAssignmentIdentity(settings); err != nil {
		t.Fatalf("owner-only TLS key rejected: %v", err)
	}
}

func TestHubAssignmentListenerClosesSocketWhenCertificateFailsToLoad(t *testing.T) {
	listener := assignmentTestListener(t)
	cfg := config.Config{AgentMode: "hub"}
	server := newRelaySNMPAssignmentTLSServer(listener.Addr().String(), cfg, &http.Client{})
	settings := config.RelaySNMPAssignmentTLS{CertFile: filepath.Join(t.TempDir(), "missing.pem")}
	if err := serveRelaySNMPAssignmentTLS(context.Background(), server, listener, settings); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing certificate failure, got %v", err)
	}
	_ = listener.SetDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := listener.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("listener remains open after startup failure: %v", err)
	}
}

func TestHubAssignmentTLSSettingsFailClosed(t *testing.T) {
	cfg := config.Config{AgentMode: "hub", APIBaseURL: "https://localhost", Agent: config.AgentCfg{Token: "fixture-token"}}
	dir := t.TempDir()
	t.Setenv("RELAY_SNMP_ASSIGNMENT_TLS_LISTEN_ADDR", "127.0.0.1:0")
	t.Setenv("RELAY_SNMP_ASSIGNMENT_TLS_CERT_FILE", filepath.Join(dir, "missing.pem"))
	t.Setenv("RELAY_SNMP_ASSIGNMENT_TLS_KEY_FILE", "relative-key.pem")
	log := &assignmentTestLog{}
	t.Setenv("RELAY_SNMP_ASSIGNMENT_ENABLED", "false")
	ServeRelaySNMPAssignmentTLS(context.Background(), cfg, log)
	if log.lastError != "" {
		t.Fatal("disabled listener tried to start")
	}
	t.Setenv("RELAY_SNMP_ASSIGNMENT_ENABLED", "true")
	ServeRelaySNMPAssignmentTLS(context.Background(), cfg, log)
	if log.lastError != "relay_snmp_assignment_tls_invalid_config" {
		t.Fatalf("expected invalid configuration, got %q", log.lastError)
	}
	t.Setenv("RELAY_SNMP_ASSIGNMENT_TLS_KEY_FILE", filepath.Join(dir, "missing.key"))
	ServeRelaySNMPAssignmentTLS(context.Background(), cfg, log)
	if log.lastError != "relay_snmp_assignment_tls_listener_failed" {
		t.Fatalf("expected a sanitized startup error, got %q", log.lastError)
	}
}

type assignmentTestLog struct {
	testHubLogger
	lastError string
}

func (l *assignmentTestLog) Error(message string) { l.lastError = message }

func assignmentTestListener(t *testing.T) *net.TCPListener {
	t.Helper()
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func writeAssignmentTLSFixture(t *testing.T) (config.RelaySNMPAssignmentTLS, *x509.CertPool) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the TLS listener fixture uses Unix owner-only permissions")
	}
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	certificate := fixture.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	settings := config.RelaySNMPAssignmentTLS{
		CertFile: filepath.Join(dir, "hub.crt"),
		KeyFile:  filepath.Join(dir, "hub.key"),
	}
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})
	if err := os.WriteFile(settings.CertFile, certificatePEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.KeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0600); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	return settings, roots
}
