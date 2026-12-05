package tlspolicy

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testCA struct {
	cert    *x509.Certificate
	key     *ecdsa.PrivateKey
	pemFile string
}

func newTestCA(t *testing.T, dir, name string) testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	pemFile := filepath.Join(dir, name+".pem")
	require.NoError(t, os.WriteFile(pemFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	return testCA{cert: cert, key: key, pemFile: pemFile}
}

func issueClientCert(t *testing.T, ca testCA, cn string, notAfter time.Time) (tls.Certificate, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, leaf
}

func issueServerCert(t *testing.T, ca testCA) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(99),
		Subject:      pkix.Name{CommonName: "localhost"},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func writeCRL(t *testing.T, ca testCA, path string, revoked ...*big.Int) {
	t.Helper()
	tmpl := &x509.RevocationList{
		Number:     big.NewInt(1),
		ThisUpdate: time.Now().Add(-time.Hour),
		NextUpdate: time.Now().Add(24 * time.Hour),
	}
	for _, serial := range revoked {
		tmpl.RevokedCertificateEntries = append(tmpl.RevokedCertificateEntries, x509.RevocationListEntry{
			SerialNumber:   serial,
			RevocationTime: time.Now(),
		})
	}
	der, err := x509.CreateRevocationList(rand.Reader, tmpl, ca.cert, ca.key)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der}), 0o600))
}

// startTestServer runs a TLS server with the client auth options and returns its address.
func startTestServer(t *testing.T, ca testCA, opts ClientCertOptions) (string, *x509.CertPool) {
	t.Helper()
	serverCert := issueServerCert(t, ca)
	cfg, err := ServerConfig(tls.VersionTLS13, ProfileModern)
	require.NoError(t, err)
	cfg.Certificates = []tls.Certificate{serverCert}
	_, err = ConfigureClientAuth(cfg, opts)
	require.NoError(t, err)

	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				if err := conn.(*tls.Conn).Handshake(); err != nil {
					_ = conn.Close()
					return
				}
				_, _ = conn.Write([]byte{1})
				_ = conn.Close()
			}()
		}
	}()

	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)
	return ln.Addr().String(), pool
}

func dialWithClientCert(t *testing.T, addr string, pool *x509.CertPool, cert *tls.Certificate) (tls.ConnectionState, error) {
	t.Helper()
	cfg := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13}
	if cert != nil {
		cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return cert, nil
		}
	}
	conn, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		return tls.ConnectionState{}, err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.Handshake(); err != nil {
		return tls.ConnectionState{}, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 1)
	if _, err := conn.Read(buf); err != nil {
		return tls.ConnectionState{}, err
	}
	return conn.ConnectionState(), nil
}

func TestClientCertMatrix(t *testing.T) {
	dir := t.TempDir()
	ca := newTestCA(t, dir, "test-ca")
	otherCA := newTestCA(t, dir, "other-ca")

	validCert, _ := issueClientCert(t, ca, "valid-client", time.Now().Add(time.Hour))
	expiredCert, _ := issueClientCert(t, ca, "expired-client", time.Now().Add(-time.Minute))
	wrongCACert, _ := issueClientCert(t, otherCA, "wrong-ca-client", time.Now().Add(time.Hour))

	t.Run("require", func(t *testing.T) {
		addr, pool := startTestServer(t, ca, ClientCertOptions{CAFile: ca.pemFile, Mode: ClientCertRequire})

		_, err := dialWithClientCert(t, addr, pool, nil)
		assert.Error(t, err, "no certificate must be refused in require mode")

		state, err := dialWithClientCert(t, addr, pool, &validCert)
		require.NoError(t, err)
		assert.Equal(t, tls.X25519MLKEM768, state.CurveID, "hybrid key exchange must survive client certs")

		_, err = dialWithClientCert(t, addr, pool, &wrongCACert)
		assert.Error(t, err, "certificate from another CA must be refused")

		_, err = dialWithClientCert(t, addr, pool, &expiredCert)
		assert.Error(t, err, "expired certificate must be refused")
	})

	t.Run("request", func(t *testing.T) {
		addr, pool := startTestServer(t, ca, ClientCertOptions{CAFile: ca.pemFile, Mode: ClientCertRequest})

		_, err := dialWithClientCert(t, addr, pool, nil)
		assert.NoError(t, err, "no certificate must be accepted in request mode")

		_, err = dialWithClientCert(t, addr, pool, &validCert)
		assert.NoError(t, err)

		_, err = dialWithClientCert(t, addr, pool, &wrongCACert)
		assert.Error(t, err, "a bad presented certificate must be refused even in request mode")
	})

	t.Run("off", func(t *testing.T) {
		addr, pool := startTestServer(t, ca, ClientCertOptions{CAFile: ca.pemFile, Mode: ClientCertOff})
		_, err := dialWithClientCert(t, addr, pool, nil)
		assert.NoError(t, err)
	})
}

func TestClientCertRevokedAndReload(t *testing.T) {
	dir := t.TempDir()
	ca := newTestCA(t, dir, "test-ca")
	crlFile := filepath.Join(dir, "ca.crl")
	writeCRL(t, ca, crlFile)

	validCert, leaf := issueClientCert(t, ca, "valid-client", time.Now().Add(time.Hour))
	addr, pool := startTestServer(t, ca, ClientCertOptions{CAFile: ca.pemFile, CRLFile: crlFile, Mode: ClientCertRequire})

	_, err := dialWithClientCert(t, addr, pool, &validCert)
	require.NoError(t, err, "unrevoked certificate must connect")

	// Revoke the certificate; the watcher must pick up the CRL change without a restart.
	writeCRL(t, ca, crlFile, leaf.SerialNumber)
	require.NoError(t, os.Chtimes(crlFile, time.Now(), time.Now().Add(time.Second)))
	require.Eventually(t, func() bool {
		_, err := dialWithClientCert(t, addr, pool, &validCert)
		return err != nil
	}, 5*time.Second, 100*time.Millisecond, "revoked certificate must be refused after CRL reload")
}

func TestConfigureClientAuthStartupValidation(t *testing.T) {
	dir := t.TempDir()
	ca := newTestCA(t, dir, "test-ca")

	_, err := ConfigureClientAuth(&tls.Config{}, ClientCertOptions{CAFile: filepath.Join(dir, "missing.pem"), Mode: ClientCertRequire})
	assert.Error(t, err, "require mode with an unreadable CA file must fail startup")

	_, err = ConfigureClientAuth(&tls.Config{}, ClientCertOptions{Mode: ClientCertRequire})
	assert.Error(t, err, "require mode without a CA file must fail startup")

	w, err := ConfigureClientAuth(&tls.Config{}, ClientCertOptions{Mode: ClientCertOff})
	assert.NoError(t, err)
	assert.Nil(t, w)

	// An empty CA file must fail in require mode.
	empty := filepath.Join(dir, "empty.pem")
	require.NoError(t, os.WriteFile(empty, []byte("not a pem"), 0o600))
	_, err = ConfigureClientAuth(&tls.Config{}, ClientCertOptions{CAFile: empty, Mode: ClientCertRequire})
	assert.Error(t, err)

	// A good CA file starts cleanly.
	w, err = ConfigureClientAuth(&tls.Config{}, ClientCertOptions{CAFile: ca.pemFile, Mode: ClientCertRequire})
	assert.NoError(t, err)
	assert.NotNil(t, w)
}

func TestParseClientCertMode(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want ClientCertMode
	}{
		{"", ClientCertOff},
		{"off", ClientCertOff},
		{"request", ClientCertRequest},
		{"require", ClientCertRequire},
	} {
		got, err := ParseClientCertMode(tc.in)
		require.NoError(t, err)
		assert.Equal(t, tc.want, got)
	}
	_, err := ParseClientCertMode("bogus")
	assert.Error(t, err)
}

func TestWeakClientCertRefused(t *testing.T) {
	// Weak-key leaf certificates never reach the verification callback in a
	// real handshake only because generation is restricted; check the strength
	// gate directly.
	cert := &x509.Certificate{SignatureAlgorithm: x509.SHA1WithRSA}
	assert.Error(t, CheckCertificateStrength(cert))
}
