package grpc

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientTLSConfigNegotiatesHybridCurve(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates:     []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{tls.X25519MLKEM768, tls.X25519},
	})
	require.NoError(t, err)
	defer ln.Close()

	done := make(chan tls.ConnectionState, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		server := conn.(*tls.Conn)
		if err := server.Handshake(); err == nil {
			done <- server.ConnectionState()
		}
		_ = server.Close()
	}()

	clientConfig := clientTLSConfig(nil)
	clientConfig.InsecureSkipVerify = true //nolint:gosec // self-signed test certificate
	conn, err := tls.Dial("tcp", ln.Addr().String(), clientConfig)
	require.NoError(t, err)
	assert.Equal(t, tls.X25519MLKEM768, conn.ConnectionState().CurveID)
	_ = conn.Close()

	select {
	case state := <-done:
		assert.Equal(t, tls.X25519MLKEM768, state.CurveID)
	case <-time.After(3 * time.Second):
		t.Fatal("server handshake did not finish")
	}
}
