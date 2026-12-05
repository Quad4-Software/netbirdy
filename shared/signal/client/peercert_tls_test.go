package client

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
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

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/netbirdio/netbird/shared/peerauth"
	"github.com/netbirdio/netbird/shared/peerauth/peercert"
	sigProto "github.com/netbirdio/netbird/shared/signal/proto"
	"github.com/netbirdio/netbird/signal/server"
	"github.com/netbirdio/netbird/util/tlspolicy"
)

var (
	testTLSCACert *x509.Certificate
	testTLSCAKey  *ecdsa.PrivateKey
)

// TestMain writes the test CA before anything can cache the system
// certificate pool, so the TLS client trusts the test server.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "signal-test-ca")
	if err == nil {
		if caFile, cert, key := writeTestCA(dir); cert != nil {
			os.Setenv("SSL_CERT_FILE", caFile) //nolint:errcheck
			testTLSCACert = cert
			testTLSCAKey = key
		}
	}
	os.Exit(m.Run())
}

func writeTestCA(dir string) (string, *x509.Certificate, *ecdsa.PrivateKey) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", nil, nil
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "signal-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return "", nil, nil
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return "", nil, nil
	}
	caFile := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		return "", nil, nil
	}
	return caFile, cert, key
}

func issueSignalServerCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, testTLSCACert, &key.PublicKey, testTLSCAKey)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// serveTestSignalExchangeTLS runs the signal service on a TLS listener that
// requires peer-auth client certificates.
func serveTestSignalExchangeTLS(t *testing.T, impl sigProto.SignalExchangeServer, keys peerauth.TokenKeys) string {
	t.Helper()
	serverCert := issueSignalServerCert(t)
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		MinVersion:   tls.VersionTLS13,
	}
	_, err := tlspolicy.ConfigureClientAuth(tlsCfg, tlspolicy.ClientCertOptions{
		Mode:         tlspolicy.ClientCertPeerAuth,
		PeerAuthKeys: keys,
	})
	require.NoError(t, err)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	// gRPC credentials set the h2 ALPN the client requires, exactly like the
	// production signal server. The client certificate configuration rides
	// along through GetConfigForClient.
	s := grpc.NewServer(grpc.Creds(credentials.NewTLS(tlsCfg)))
	sigProto.RegisterSignalExchangeServer(s, impl)
	go func() {
		_ = s.Serve(lis)
	}()
	t.Cleanup(s.Stop)
	return lis.Addr().String()
}

// TestClient_PeerAuthCertModeSignal runs a real Signal behind TLS in the
// peer-auth mode: the client presents its token certificate automatically,
// and a client without a token fails at the TLS handshake already.
func TestClient_PeerAuthCertModeSignal(t *testing.T) {
	if testTLSCACert == nil {
		t.Skip("test CA was not prepared in TestMain")
	}
	mgmtPub, mgmtKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	keys, err := peerauth.NewEd25519Keys([]ed25519.PublicKey{mgmtPub})
	require.NoError(t, err)
	signal, err := server.NewServerWithPeerAuth(context.Background(), otel.Meter(""), server.PeerAuthConfig{
		Keys:      keys,
		Hostnames: []string{"127.0.0.1"},
		Required:  true,
	})
	require.NoError(t, err)
	t.Cleanup(signal.Stop)
	addr := serveTestSignalExchangeTLS(t, signal, keys)
	t.Cleanup(func() { peercert.Shared.Clear() })

	key, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	authPub, authKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	token, err := peerauth.IssueEd25519Token(mgmtKey, peerauth.Token{
		Expiry:  time.Now().Add(time.Hour),
		WGPub:   key.PublicKey(),
		AuthPub: authPub,
	})
	require.NoError(t, err)

	// In production the token arrives with the first management sync, so by
	// the time the signal client reconnects the provider already holds the
	// material. Prime it the same way authCredentials.update does.
	require.NoError(t, peercert.Shared.Update(authKey, token))

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client, err := NewClient(ctx, addr, key, true, WithAuthKey(authKey))
	require.NoError(t, err, "a peer with a token must pass the TLS layer and connect")
	t.Cleanup(func() { _ = client.Close() })
	client.UpdateAuthToken(token)

	// A legacy client without a token presents no certificate and the TLS
	// handshake itself must fail, before any signal message.
	peercert.Shared.Clear()
	legacyKey, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	strangerCtx, strangerCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer strangerCancel()
	_, err = NewClient(strangerCtx, addr, legacyKey, true)
	require.Error(t, err, "a client without a certificate must fail the TLS handshake")
}
