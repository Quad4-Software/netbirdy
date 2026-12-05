package tlspolicy

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"

	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/netbirdio/netbird/shared/peerauth"
	"github.com/netbirdio/netbird/shared/peerauth/peercert"
)

type peerAuthFixture struct {
	keys    peerauth.TokenKeys
	authKey ed25519.PrivateKey
	token   []byte
}

func newPeerAuthFixture(t *testing.T) peerAuthFixture {
	t.Helper()
	mgmtPub, mgmtKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	authPub, authKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	wgKey, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	token, err := peerauth.IssueEd25519Token(mgmtKey, peerauth.Token{
		Expiry:  time.Now().Add(48 * time.Hour),
		WGPub:   wgKey.PublicKey(),
		AuthPub: authPub,
	})
	require.NoError(t, err)
	keys, err := peerauth.NewEd25519Keys([]ed25519.PublicKey{mgmtPub})
	require.NoError(t, err)
	return peerAuthFixture{keys: keys, authKey: authKey, token: token}
}

func peerAuthCert(t *testing.T, f peerAuthFixture) *tls.Certificate {
	t.Helper()
	p := &peercert.Provider{}
	require.NoError(t, p.Update(f.authKey, f.token))
	cert, err := p.GetClientCertificate(nil)
	require.NoError(t, err)
	require.NotEmpty(t, cert.Certificate)
	return cert
}

func startPeerAuthServer(t *testing.T, ca testCA, opts ClientCertOptions) (string, *x509.CertPool) {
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

func TestPeerAuthModeMatrix(t *testing.T) {
	dir := t.TempDir()
	ca := newTestCA(t, dir, "ca")
	f := newPeerAuthFixture(t)
	validCert := peerAuthCert(t, f)

	modes := []ClientCertMode{ClientCertPeerAuth, ClientCertPeerAuthOrCA}
	for _, mode := range modes {
		t.Run(string(mode), func(t *testing.T) {
			opts := ClientCertOptions{Mode: mode, PeerAuthKeys: f.keys}
			if mode == ClientCertPeerAuthOrCA {
				opts.CAFile = ca.pemFile
			}
			addr, pool := startPeerAuthServer(t, ca, opts)

			// A valid peer-auth certificate connects.
			state, err := dialWithClientCert(t, addr, pool, validCert)
			require.NoError(t, err, "valid peer auth certificate must connect")
			require.Equal(t, tls.X25519MLKEM768, state.CurveID, "hybrid key exchange survives client authentication")

			// No certificate is refused at the handshake.
			_, err = dialWithClientCert(t, addr, pool, nil)
			require.Error(t, err, "a client without a certificate must be refused")

			// A random self-signed Ed25519 certificate without a token is refused.
			_, randomKey, err := ed25519.GenerateKey(rand.Reader)
			require.NoError(t, err)
			stranger := selfSignedEd25519(t, randomKey)
			_, err = dialWithClientCert(t, addr, pool, stranger)
			require.Error(t, err, "a self-signed certificate without a valid token must be refused")
		})
	}
}

// TestPeerAuthOptionalMode covers the migration mode: a client without a
// certificate connects, a valid peer-auth certificate connects, and a
// presented but invalid certificate is still refused.
func TestPeerAuthOptionalMode(t *testing.T) {
	dir := t.TempDir()
	ca := newTestCA(t, dir, "ca")
	f := newPeerAuthFixture(t)
	validCert := peerAuthCert(t, f)

	opts := ClientCertOptions{Mode: ClientCertPeerAuthOptional, PeerAuthKeys: f.keys}
	addr, pool := startPeerAuthServer(t, ca, opts)

	_, err := dialWithClientCert(t, addr, pool, nil)
	require.NoError(t, err, "a client without a certificate must connect in optional mode")

	state, err := dialWithClientCert(t, addr, pool, validCert)
	require.NoError(t, err, "a valid peer auth certificate must connect")
	require.Equal(t, tls.X25519MLKEM768, state.CurveID, "hybrid key exchange survives client authentication")

	_, randomKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	stranger := selfSignedEd25519(t, randomKey)
	_, err = dialWithClientCert(t, addr, pool, stranger)
	require.Error(t, err, "a presented but invalid certificate must be refused even in optional mode")
}

func TestPeerAuthOrCAAcceptsCACert(t *testing.T) {
	dir := t.TempDir()
	ca := newTestCA(t, dir, "ca")
	f := newPeerAuthFixture(t)
	caSigned, _ := issueClientCert(t, ca, "byo-client", time.Now().Add(time.Hour))

	opts := ClientCertOptions{Mode: ClientCertPeerAuthOrCA, PeerAuthKeys: f.keys, CAFile: ca.pemFile}
	addr, pool := startPeerAuthServer(t, ca, opts)

	_, err := dialWithClientCert(t, addr, pool, &caSigned)
	require.NoError(t, err, "a CA-signed certificate must connect in peer-auth-or-ca mode")
}

func TestPeerAuthModesRequireKeys(t *testing.T) {
	cfg := &tls.Config{}
	for _, mode := range []ClientCertMode{ClientCertPeerAuth, ClientCertPeerAuthOrCA} {
		_, err := ConfigureClientAuth(cfg, ClientCertOptions{Mode: mode})
		require.Error(t, err, "mode %s without Management keys must refuse to configure", mode)
	}
}

func selfSignedEd25519(t *testing.T, key ed25519.PrivateKey) *tls.Certificate {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "stranger"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	require.NoError(t, err)
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestPeerAuthSessionsDoNotResume(t *testing.T) {
	dir := t.TempDir()
	ca := newTestCA(t, dir, "ca")
	f := newPeerAuthFixture(t)
	validCert := peerAuthCert(t, f)
	opts := ClientCertOptions{Mode: ClientCertPeerAuth, PeerAuthKeys: f.keys}
	addr, pool := startPeerAuthServer(t, ca, opts)

	cache := tls.NewLRUClientSessionCache(8)
	dial := func() tls.ConnectionState {
		cfg := &tls.Config{
			RootCAs:            pool,
			MinVersion:         tls.VersionTLS13,
			ClientSessionCache: cache,
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				return validCert, nil
			},
		}
		conn, err := tls.Dial("tcp", addr, cfg)
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		buf := make([]byte, 1)
		_, _ = conn.Read(buf)
		return conn.ConnectionState()
	}

	first := dial()
	require.False(t, first.DidResume)
	second := dial()
	require.False(t, second.DidResume, "client-auth listeners must not resume sessions: verification reruns every connection")
}
