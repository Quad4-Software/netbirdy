//go:build unix

package clientcert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"time"

	"os"
	"path/filepath"
	"testing"

	"github.com/netbirdio/netbird/util/tlspolicy"
)

func writeTestCert(t *testing.T, dir string) (certFile, keyFile string) {
	t.Helper()
	certPEM, keyPEM := generateTestPair(t)
	certFile = filepath.Join(dir, "client.pem")
	keyFile = filepath.Join(dir, "client.key")
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile
}

func TestConfigureFromEnv(t *testing.T) {
	t.Cleanup(func() { tlspolicy.SetClientCertificateReloader(nil) })
	dir := t.TempDir()
	certFile, keyFile := writeTestCert(t, dir)
	t.Setenv(EnvClientCertFile, certFile)
	t.Setenv(EnvClientKeyFile, keyFile)
	if err := Configure(nil); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if tlspolicy.ClientCertificateReloaderForProcess() == nil {
		t.Fatal("expected a registered reloader")
	}
}

func TestConfigureUnsetClears(t *testing.T) {
	t.Cleanup(func() { tlspolicy.SetClientCertificateReloader(nil) })
	dir := t.TempDir()
	certFile, keyFile := writeTestCert(t, dir)
	t.Setenv(EnvClientCertFile, certFile)
	t.Setenv(EnvClientKeyFile, keyFile)
	if err := Configure(nil); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	t.Setenv(EnvClientCertFile, "")
	t.Setenv(EnvClientKeyFile, "")
	if err := Configure(nil); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	if tlspolicy.ClientCertificateReloaderForProcess() != nil {
		t.Fatal("expected the reloader to be cleared")
	}
}

func TestConfigureRejectsHalfConfiguration(t *testing.T) {
	t.Cleanup(func() { tlspolicy.SetClientCertificateReloader(nil) })
	dir := t.TempDir()
	certFile, _ := writeTestCert(t, dir)
	t.Setenv(EnvClientCertFile, certFile)
	t.Setenv(EnvClientKeyFile, "")
	if err := Configure(nil); err == nil {
		t.Fatal("expected an error when only the certificate is set")
	}
}

func TestConfigureRejectsLooseKeyPermissions(t *testing.T) {
	t.Cleanup(func() { tlspolicy.SetClientCertificateReloader(nil) })
	dir := t.TempDir()
	certFile, keyFile := writeTestCert(t, dir)
	if err := os.Chmod(keyFile, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvClientCertFile, certFile)
	t.Setenv(EnvClientKeyFile, keyFile)
	if err := Configure(nil); err == nil {
		t.Fatal("expected an error for a group or world readable key")
	}
}

func generateTestPair(t *testing.T) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test-client"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM
}
