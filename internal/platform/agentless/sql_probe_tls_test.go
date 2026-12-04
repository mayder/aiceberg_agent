package agentless

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSQLProbeTLSVerifiesExplicitLeafAndChain(t *testing.T) {
	leaf, ca := mysqlTLSFixture(t)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{leaf}, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	defer server.Close()
	digest := sha256.Sum256(leaf.Certificate[0])
	pin := hex.EncodeToString(digest[:])
	for _, tc := range []struct {
		name, ca, fingerprint string
		accept, invalid       bool
	}{
		{"matched", ca, pin, true, false},
		{"missing SAN", ca, "", false, false},
		{"wrong leaf", ca, strings.Repeat("00", sha256.Size), false, false},
		{"wrong chain", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: httptestCertificate(t)})), pin, false, false},
		{"pin without CA", "", pin, false, true},
		{"invalid pin", ca, "invalid", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trust, err := sqlProbeTLS("127.0.0.1", tc.ca, tc.fingerprint)
			if tc.invalid {
				if err != errSQLTLSPolicy {
					t.Fatalf("expected invalid credential, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			client := http.Client{Transport: &http.Transport{TLSClientConfig: trust}, Timeout: 3 * time.Second}
			defer client.CloseIdleConnections()
			resp, err := client.Get(server.URL)
			if resp != nil {
				resp.Body.Close()
			}
			if (err == nil) != tc.accept {
				t.Fatalf("unexpected TLS result: %v", err)
			}
		})
	}
}

func TestPostgresConfigAcceptsPinnedSelfIssuedLeaf(t *testing.T) {
	t.Setenv("PGSERVICE", "")
	key := mysqlTLSKey(t)
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "other-host"},
		DNSNames: []string{"other-host"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(der)
	cfg, err := postgresConnectionConfig(postgresProfile{
		Host: "127.0.0.1", Port: 5432, Database: "postgres", User: "collector", Password: "fixture",
		CAPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), CertSHA256: hex.EncodeToString(digest[:]),
	}, 2000)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RequireAuth != "scram-sha-256" || cfg.Fallbacks != nil || cfg.TLSConfig.VerifyConnection == nil {
		t.Fatal("PostgreSQL must retain TLS and SCRAM requirements")
	}
	if err := cfg.TLSConfig.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}); err != nil {
		t.Fatal(err)
	}
}

func httptestCertificate(t *testing.T) []byte {
	t.Helper()
	s := httptest.NewTLSServer(http.NotFoundHandler())
	defer s.Close()
	return s.Certificate().Raw
}

func mysqlTLSFixture(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	now := time.Now()
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "MySQL Endpoint CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "MySQL Endpoint Server"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	caKey, leafKey := mysqlTLSKey(t), mysqlTLSKey(t)
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{leafDER, caDER}, PrivateKey: leafKey},
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
}

func mysqlTLSKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}
