// Package tlsconf builds the TLS settings for the private network: one private CA signs the certificates of this
// service, Kamailio and Asterisk, and every connection between them checks the other side's certificate (mutual TLS).
package tlsconf

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
)

type Files struct{ Cert, Key, CA string }

func (f Files) Set() bool { return f.Cert != "" && f.Key != "" && f.CA != "" }

func (f Files) load() (tls.Certificate, *x509.CertPool, error) {
	cert, err := tls.LoadX509KeyPair(f.Cert, f.Key)
	if err != nil {
		return cert, nil, err
	}
	pem, err := os.ReadFile(f.CA)
	if err != nil {
		return cert, nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return cert, nil, errors.New("tlsconf: no certificates in the CA file")
	}
	return cert, pool, nil
}

// Server accepts only clients with a certificate from the private CA.
func (f Files) Server() (*tls.Config, error) {
	cert, pool, err := f.load()
	if err != nil {
		return nil, err
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientCAs: pool,
		ClientAuth: tls.RequireAndVerifyClientCert}, nil
}

// Client trusts only servers with a certificate from the private CA, and shows this service's own certificate.
func (f Files) Client() (*tls.Config, error) {
	cert, pool, err := f.load()
	if err != nil {
		return nil, err
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}, RootCAs: pool}, nil
}
