package tlspolicy

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"

	"crypto/tls"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writePairFiles(t *testing.T, dir, cn string) (string, string) {
	t.Helper()
	return writePairFilesWithCA(t, dir, newTestCA(t, dir, "client-ca"), cn)
}

func writePairFilesWithCA(t *testing.T, dir string, ca testCA, cn string) (string, string) {
	t.Helper()
	cert, _ := issueClientCert(t, ca, cn, time.Now().Add(time.Hour))
	certFile := filepath.Join(dir, cn+"-cert.pem")
	keyFile := filepath.Join(dir, cn+"-key.pem")
	writeCertAndKey(t, cert, certFile, keyFile)
	return certFile, keyFile
}

func writeCertAndKey(t *testing.T, cert tls.Certificate, certFile, keyFile string) {
	t.Helper()
	var certPEM []byte
	for _, der := range cert.Certificate {
		certPEM = append(certPEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	keyDER, err := x509.MarshalECPrivateKey(cert.PrivateKey.(*ecdsa.PrivateKey))
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReloaderPicksUpRenewedCertificate(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := writePairFiles(t, dir, "first")
	r, err := NewClientCertificateReloader(certFile, keyFile)
	if err != nil {
		t.Fatalf("NewClientCertificateReloader: %v", err)
	}
	got, err := r.GetClientCertificate(nil)
	if err != nil {
		t.Fatalf("GetClientCertificate: %v", err)
	}
	first := got.Leaf.Subject.CommonName
	if first != "first" {
		t.Fatalf("expected first, got %s", first)
	}

	// Rewrite the pair with a different CN and a fresh mtime.
	ca := newTestCA(t, dir, "client-ca")
	cert, _ := issueClientCert(t, ca, "second", time.Now().Add(time.Hour))
	writeCertAndKey(t, cert, certFile, keyFile)
	for _, f := range []string{certFile, keyFile} {
		future := time.Now().Add(2 * time.Second)
		if err := os.Chtimes(f, future, future); err != nil {
			t.Fatal(err)
		}
	}

	got, err = r.GetClientCertificate(nil)
	if err != nil {
		t.Fatalf("GetClientCertificate after renewal: %v", err)
	}
	if got.Leaf.Subject.CommonName != "second" {
		t.Fatalf("expected the renewed certificate, got %s", got.Leaf.Subject.CommonName)
	}
}

func TestReloaderKeepsLastGoodWhenReloadFails(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := writePairFiles(t, dir, "good")
	r, err := NewClientCertificateReloader(certFile, keyFile)
	if err != nil {
		t.Fatalf("NewClientCertificateReloader: %v", err)
	}
	if err := os.WriteFile(certFile, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(certFile, future, future); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetClientCertificate(nil)
	if err != nil {
		t.Fatalf("expected the previous certificate, got error: %v", err)
	}
	if got.Leaf.Subject.CommonName != "good" {
		t.Fatalf("expected the last good certificate, got %s", got.Leaf.Subject.CommonName)
	}
}

func TestReloaderRefusesBadStartup(t *testing.T) {
	dir := t.TempDir()
	certFile := filepath.Join(dir, "missing.pem")
	keyFile := filepath.Join(dir, "missing.key")
	if _, err := NewClientCertificateReloader(certFile, keyFile); err == nil {
		t.Fatal("expected an error for missing files")
	}
}

func TestClientCertHandshakeEndToEnd(t *testing.T) {
	dir := t.TempDir()
	ca := newTestCA(t, dir, "server-ca")
	serverCert := issueServerCert(t, ca)
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)

	serverCfg := &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
		MinVersion:   tls.VersionTLS13,
	}
	if err := ApplyServer(serverCfg, tls.VersionTLS13, ProfileModern); err != nil {
		t.Fatal(err)
	}

	ln, err := tls.Listen("tcp", "127.0.0.1:0", serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			tc := conn.(*tls.Conn)
			_ = tc.Handshake()
			tc.Close()
		}
	}()

	certFile, keyFile := writePairFilesWithCA(t, dir, ca, "agent")
	r, err := NewClientCertificateReloader(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	clientCfg := &tls.Config{
		RootCAs:              pool,
		ServerName:           "localhost",
		GetClientCertificate: r.GetClientCertificate,
	}
	ApplyClient(clientCfg)
	conn, err := tls.Dial("tcp", ln.Addr().String(), clientCfg)
	if err != nil {
		t.Fatalf("handshake with client certificate: %v", err)
	}
	defer conn.Close()
	if conn.ConnectionState().CurveID != tls.X25519MLKEM768 {
		t.Fatalf("expected X25519MLKEM768, got %v", conn.ConnectionState().CurveID)
	}
}
