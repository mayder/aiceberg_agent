package agentless

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
)

var (
	errSQLPeerIdentity = errors.New("sql_server_certificate_not_verified")
	errSQLTLSPolicy    = errors.New("invalid_sql_tls_policy")
)

func sqlProbeTLS(host, caPEM, certSHA256 string) (*tls.Config, error) {
	trust := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if caPEM != "" {
		trust.RootCAs = x509.NewCertPool()
		if !trust.RootCAs.AppendCertsFromPEM([]byte(caPEM)) {
			return nil, errSQLTLSPolicy
		}
	}
	if certSHA256 == "" {
		return trust, nil
	}
	digest, err := hex.DecodeString(certSHA256)
	if trust.RootCAs == nil || err != nil || len(digest) != sha256.Size {
		return nil, errSQLTLSPolicy
	}
	// A pinned leaf establishes identity when the certificate's SAN cannot
	// identify the endpoint. VerifyConnection still enforces explicit trust.
	trust.InsecureSkipVerify = true
	trust.VerifyConnection = func(state tls.ConnectionState) error {
		return verifySQLPinnedCertificate(state.PeerCertificates, trust.RootCAs, digest)
	}
	return trust, nil
}

func verifySQLPinnedCertificate(chain []*x509.Certificate, roots *x509.CertPool, digest []byte) error {
	if len(chain) == 0 {
		return errSQLPeerIdentity
	}
	actual := sha256.Sum256(chain[0].Raw)
	if subtle.ConstantTimeCompare(actual[:], digest) != 1 {
		return errSQLPeerIdentity
	}
	intermediates := x509.NewCertPool()
	for _, cert := range chain[1:] {
		intermediates.AddCert(cert)
	}
	if _, err := chain[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates}); err != nil {
		return errSQLPeerIdentity
	}
	return nil
}
