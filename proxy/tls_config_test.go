package proxy

import (
	"context"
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

func writeTLSConfigTestCert(t *testing.T, dir string) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "proxy.test"},
		DNSNames:     []string{"proxy.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	keyDER, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "tls.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tls.key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600))
}

func staticTestTLSConfig(t *testing.T, minVersion uint16) *tls.Config {
	t.Helper()

	dir := t.TempDir()
	writeTLSConfigTestCert(t, dir)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	s := &Server{
		Logger:               quietLifecycleLogger(),
		CertificateDirectory: dir,
		CertificateFile:      "tls.crt",
		CertificateKeyFile:   "tls.key",
		MinTLSVersion:        minVersion,
	}
	cfg, err := s.configureTLS(ctx)
	require.NoError(t, err)
	return cfg
}

type handshakeResult struct {
	state tls.ConnectionState
	err   error
}

func handshakeTLS(t *testing.T, serverConfig, clientConfig *tls.Config) (handshakeResult, handshakeResult) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()

	serverDone := make(chan handshakeResult, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverDone <- handshakeResult{err: err}
			return
		}
		defer conn.Close()

		serverConn := tls.Server(conn, serverConfig)
		err = serverConn.Handshake()
		result := handshakeResult{err: err}
		if err == nil {
			result.state = serverConn.ConnectionState()
		}
		serverDone <- result
	}()

	clientConn, clientErr := tls.Dial("tcp", listener.Addr().String(), clientConfig)
	clientResult := handshakeResult{err: clientErr}
	if clientErr == nil {
		clientResult.state = clientConn.ConnectionState()
		_ = clientConn.Close()
	}

	select {
	case serverResult := <-serverDone:
		return serverResult, clientResult
	case <-time.After(3 * time.Second):
		t.Fatal("server handshake did not finish")
		return handshakeResult{}, handshakeResult{}
	}
}

func TestDefaultTLSRefusesTLS12Clients(t *testing.T) {
	serverConfig := staticTestTLSConfig(t, 0)
	_, clientResult := handshakeTLS(t, serverConfig, &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // self-signed test certificate
		MinVersion:         tls.VersionTLS12,
		MaxVersion:         tls.VersionTLS12,
	})

	require.Error(t, clientResult.err)
	assert.Contains(t, clientResult.err.Error(), "protocol version")
}

func TestDefaultTLSNegotiatesX25519MLKEM768(t *testing.T) {
	serverConfig := staticTestTLSConfig(t, 0)
	serverResult, clientResult := handshakeTLS(t, serverConfig, &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // self-signed test certificate
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
	})

	require.NoError(t, clientResult.err)
	require.NoError(t, serverResult.err)
	assert.Equal(t, uint16(tls.VersionTLS13), clientResult.state.Version)
	assert.Equal(t, tls.X25519MLKEM768, clientResult.state.CurveID)
	assert.Equal(t, tls.X25519MLKEM768, serverResult.state.CurveID)
}

func TestTLS12OptInUsesECDHEAEAD(t *testing.T) {
	serverConfig := staticTestTLSConfig(t, tls.VersionTLS12)
	serverResult, clientResult := handshakeTLS(t, serverConfig, &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // self-signed test certificate
		MinVersion:         tls.VersionTLS12,
		MaxVersion:         tls.VersionTLS12,
	})

	require.NoError(t, clientResult.err)
	require.NoError(t, serverResult.err)
	assert.Equal(t, uint16(tls.VersionTLS12), clientResult.state.Version)
	assert.Contains(t, tls12CipherSuites(), clientResult.state.CipherSuite)
}

func TestEffectiveMinTLSVersion(t *testing.T) {
	version, err := effectiveMinTLSVersion(0)
	require.NoError(t, err)
	assert.Equal(t, uint16(tls.VersionTLS13), version)

	version, err = effectiveMinTLSVersion(tls.VersionTLS12)
	require.NoError(t, err)
	assert.Equal(t, uint16(tls.VersionTLS12), version)

	_, err = effectiveMinTLSVersion(tls.VersionTLS11)
	require.Error(t, err)
}
