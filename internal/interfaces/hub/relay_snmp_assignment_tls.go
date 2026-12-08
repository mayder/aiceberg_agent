package hub

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/httpx"
	"github.com/you/aiceberg_agent/internal/common/logger"
	"github.com/you/aiceberg_agent/internal/common/relayprobe"
	"github.com/you/aiceberg_agent/internal/data/local/safefile"
)

const (
	relayAssignmentCertificateMaxBytes = 1 << 20
	relayAssignmentPrivateKeyMaxBytes  = 64 << 10
)

func ServeRelaySNMPAssignmentTLS(ctx context.Context, cfg config.Config, log logger.Logger) {
	settings := cfg.RelaySNMPAssignmentTLS()
	if settings == (config.RelaySNMPAssignmentTLS{}) || ctx.Err() != nil {
		return
	}
	if settings.Addr == "" || !filepath.IsAbs(settings.CertFile) || !filepath.IsAbs(settings.KeyFile) ||
		cfg.Agent.Token == "" || !httpx.VerifiedHTTPS(cfg.APIEndpoint(relayprobe.AssignmentJobPath), cfg.TLSInsecureSkip) {
		log.Error("relay_snmp_assignment_tls_invalid_config")
		return
	}
	client := httpx.NewClient(cfg, 8*time.Second)
	defer client.CloseIdleConnections()
	server := newRelaySNMPAssignmentTLSServer(settings.Addr, cfg, client)
	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(ctx, "tcp", settings.Addr)
	if err == nil {
		err = serveRelaySNMPAssignmentTLS(ctx, server, listener, settings)
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) && ctx.Err() == nil {
		log.Error("relay_snmp_assignment_tls_listener_failed")
	}
}

func serveRelaySNMPAssignmentTLS(ctx context.Context, server *http.Server, listener net.Listener, settings config.RelaySNMPAssignmentTLS) error {
	defer listener.Close()
	identity, err := loadRelayAssignmentIdentity(settings)
	if err != nil {
		return err
	}
	server.TLSConfig.Certificates = []tls.Certificate{identity}
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
		}
	})
	defer func() {
		if !stop() {
			<-stopped
		}
	}()
	return server.ServeTLS(listener, "", "")
}

func loadRelayAssignmentIdentity(settings config.RelaySNMPAssignmentTLS) (tls.Certificate, error) {
	certificate, err := safefile.Read(settings.CertFile, relayAssignmentCertificateMaxBytes)
	if err != nil {
		return tls.Certificate{}, err
	}
	key, err := safefile.ReadPrivateCredential(settings.KeyFile, relayAssignmentPrivateKeyMaxBytes)
	if err != nil {
		return tls.Certificate{}, err
	}
	defer clear(key)
	return tls.X509KeyPair(certificate, key)
}

func newRelaySNMPAssignmentTLSServer(addr string, cfg config.Config, client *http.Client) *http.Server {
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	mux := http.NewServeMux()
	registerRelaySNMPAssignmentRoutes(mux, cfg, client)
	registerRelaySNMPDiagnosticRoutes(mux, cfg, client, true)
	return &http.Server{
		Addr:              addr,
		Handler:           mux,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
}
