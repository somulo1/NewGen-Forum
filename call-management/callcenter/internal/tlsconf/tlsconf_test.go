package tlsconf

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, dir, name, typ string, der []byte) string {
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func files(t *testing.T) Files {
	dir := t.TempDir()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "private CA"}, NotBefore: time.Now(),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	kder, _ := x509.MarshalECPrivateKey(key)
	return Files{Cert: write(t, dir, "c.pem", "CERTIFICATE", der), Key: write(t, dir, "k.pem", "EC PRIVATE KEY", kder), CA: write(t, dir, "ca.pem", "CERTIFICATE", der)}
}

func TestMutualTLSSettings(t *testing.T) {
	f := files(t)
	if !f.Set() || (Files{Cert: "x"}).Set() {
		t.Fatal("Set")
	}
	s, err := f.Server()
	if err != nil || s.ClientCAs == nil || s.MinVersion != 0x0304 {
		t.Fatalf("server: %v", err)
	}
	c, err := f.Client()
	if err != nil || c.RootCAs == nil || len(c.Certificates) != 1 {
		t.Fatalf("client: %v", err)
	}
	bad := f
	bad.CA = f.Key
	if _, err := bad.Server(); err == nil {
		t.Fatal("a CA file without certificates was accepted")
	}
	bad.CA = filepath.Join(t.TempDir(), "missing")
	if _, err := bad.Client(); err == nil {
		t.Fatal("a missing CA file was accepted")
	}
	if _, err := (Files{Cert: "nope", Key: "nope", CA: "nope"}).Client(); err == nil {
		t.Fatal("missing certificate accepted")
	}
}
