package tlspolicy

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseMinVersion(t *testing.T) {
	v, err := ParseMinVersion("1.2")
	require.NoError(t, err)
	assert.Equal(t, uint16(tls.VersionTLS12), v)
	v, err = ParseMinVersion("1.3")
	require.NoError(t, err)
	assert.Equal(t, uint16(tls.VersionTLS13), v)
	_, err = ParseMinVersion("1.1")
	require.Error(t, err)
}

func TestParseProfile(t *testing.T) {
	p, err := ParseProfile("modern")
	require.NoError(t, err)
	assert.Equal(t, ProfileModern, p)
	p, err = ParseProfile("strict")
	require.NoError(t, err)
	assert.Equal(t, ProfileStrict, p)
	_, err = ParseProfile("legacy")
	require.Error(t, err)
}

func TestServerConfigDefaults(t *testing.T) {
	cfg, err := ServerConfig(0, "")
	require.NoError(t, err)
	assert.Equal(t, uint16(tls.VersionTLS13), cfg.MinVersion)
	assert.Equal(t, []tls.CurveID{tls.X25519MLKEM768, tls.SecP384r1MLKEM1024, tls.X25519, tls.CurveP384}, cfg.CurvePreferences)
}

func TestStrictRejectsTLS12(t *testing.T) {
	_, err := ServerConfig(tls.VersionTLS12, ProfileStrict)
	require.Error(t, err)
}

func testCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func handshake(t *testing.T, serverConfig, clientConfig *tls.Config) (tls.ConnectionState, error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	type result struct {
		state tls.ConnectionState
		err   error
	}
	done := make(chan result, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- result{err: err}
			return
		}
		defer conn.Close()
		s := tls.Server(conn, serverConfig)
		err = s.Handshake()
		done <- result{state: s.ConnectionState(), err: err}
	}()
	c, clientErr := tls.Dial("tcp", ln.Addr().String(), clientConfig)
	if clientErr == nil {
		_ = c.Close()
	}
	server := <-done
	if clientErr != nil {
		return server.state, clientErr
	}
	return server.state, server.err
}

func TestModernHandshakeMatrix(t *testing.T) {
	cert := testCertificate(t)
	server, err := ServerConfig(0, ProfileModern)
	require.NoError(t, err)
	server.Certificates = []tls.Certificate{cert}

	for _, tc := range []struct {
		name   string
		curves []tls.CurveID
		want   tls.CurveID
	}{
		{"default client", nil, tls.X25519MLKEM768},
		{"classical client", []tls.CurveID{tls.X25519, tls.CurveP256}, tls.X25519},
		{"mlkem1024 client", []tls.CurveID{tls.SecP384r1MLKEM1024, tls.X25519}, tls.SecP384r1MLKEM1024},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13, CurvePreferences: tc.curves} //nolint:gosec
			state, err := handshake(t, server, client)
			require.NoError(t, err)
			assert.Equal(t, tc.want, state.CurveID)
		})
	}
}

func TestStrictHandshake(t *testing.T) {
	cert := testCertificate(t)
	server, err := ServerConfig(0, ProfileStrict)
	require.NoError(t, err)
	server.Certificates = []tls.Certificate{cert}

	state, err := handshake(t, server, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.SecP384r1MLKEM1024}}) //nolint:gosec
	require.NoError(t, err)
	assert.Equal(t, tls.SecP384r1MLKEM1024, state.CurveID)

	_, err = handshake(t, server, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.X25519MLKEM768}}) //nolint:gosec
	require.Error(t, err)
}

func TestTLS12OptIn(t *testing.T) {
	cert := testCertificate(t)
	server, err := ServerConfig(tls.VersionTLS12, ProfileModern)
	require.NoError(t, err)
	server.Certificates = []tls.Certificate{cert}
	state, err := handshake(t, server, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}) //nolint:gosec
	require.NoError(t, err)
	assert.Equal(t, uint16(tls.VersionTLS12), state.Version)
	assert.Contains(t, TLS12CipherSuites(), state.CipherSuite)
}
