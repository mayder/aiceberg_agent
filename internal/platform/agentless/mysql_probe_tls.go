package agentless

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
)

var errMySQLPeerIdentity = errors.New("mysql_server_certificate_not_verified")

func mysqlProbeTLS(profile mysqlProbeProfile) (*tls.Config, error) {
	trust := &tls.Config{ServerName: profile.Host, MinVersion: tls.VersionTLS12}
	if profile.CAPEM != "" {
		trust.RootCAs = x509.NewCertPool()
		if !trust.RootCAs.AppendCertsFromPEM([]byte(profile.CAPEM)) {
			return nil, errMySQLCredential
		}
	}
	if profile.CertSHA256 == "" {
		return trust, nil
	}
	digest, err := hex.DecodeString(profile.CertSHA256)
	if trust.RootCAs == nil || err != nil || len(digest) != sha256.Size {
		return nil, errMySQLCredential
	}
	// For legacy certificates without SAN, the pinned leaf establishes identity.
	// VerifyConnection still requires a valid chain to the profile's explicit CA.
	trust.InsecureSkipVerify = true
	trust.VerifyConnection = func(state tls.ConnectionState) error {
		return verifyMySQLPinnedCertificate(state.PeerCertificates, trust.RootCAs, digest)
	}
	return trust, nil
}

func verifyMySQLPinnedCertificate(chain []*x509.Certificate, roots *x509.CertPool, digest []byte) error {
	if len(chain) == 0 {
		return errMySQLPeerIdentity
	}
	actual := sha256.Sum256(chain[0].Raw)
	if subtle.ConstantTimeCompare(actual[:], digest) != 1 {
		return errMySQLPeerIdentity
	}
	intermediates := x509.NewCertPool()
	for _, cert := range chain[1:] {
		intermediates.AddCert(cert)
	}
	if _, err := chain[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates}); err != nil {
		return errMySQLPeerIdentity
	}
	return nil
}
