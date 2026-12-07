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
)

func benchCert(tb testing.TB) tls.Certificate {
	tb.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "bench"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		tb.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// BenchmarkHandshake measures the cost of one loopback TLS handshake under
// each profile, so the modern vs strict overhead stays visible.
func BenchmarkHandshake(b *testing.B) {
	cert := benchCert(b)
	for _, profile := range []Profile{ProfileModern, ProfileStrict} {
		b.Run(string(profile), func(b *testing.B) {
			cfg, err := ServerConfig(tls.VersionTLS13, profile)
			if err != nil {
				b.Fatal(err)
			}
			cfg.Certificates = []tls.Certificate{cert}
			clientCfg := &tls.Config{InsecureSkipVerify: true} //nolint:gosec // loopback bench, no identity needed

			ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = ln.Close() }()
			go func() {
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					go func() {
						_ = conn.(*tls.Conn).Handshake()
						_ = conn.Close()
					}()
				}
			}()

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				conn, err := net.Dial("tcp", ln.Addr().String())
				if err != nil {
					b.Fatal(err)
				}
				tconn := tls.Client(conn, clientCfg)
				if err := tconn.Handshake(); err != nil {
					b.Fatal(err)
				}
				_ = tconn.Close()
			}
		})
	}
}
