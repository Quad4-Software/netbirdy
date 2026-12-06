package grpc

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"

	"github.com/netbirdio/netbird/shared/peerauth"
	"github.com/netbirdio/netbird/shared/peerauth/peercert"
)

type peerCertFixture struct {
	mgmtKey ed25519.PrivateKey
	mode    PeerCertMode
}

func newPeerCertFixture(t *testing.T, mode PeerCertMode) *peerCertFixture {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &peerCertFixture{mgmtKey: key, mode: mode}
}

func (f *peerCertFixture) enforcer(t *testing.T) *PeerCertEnforcer {
	t.Helper()
	e := NewPeerCertEnforcer(f.mode, f.mgmtKey)
	if e == nil {
		t.Fatalf("mode %s must build an enforcer", f.mode)
	}
	return e
}

func (f *peerCertFixture) certificate(t *testing.T, wgPub wgtypes.Key, expiry time.Time) *x509.Certificate {
	t.Helper()
	authPub, authKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	token, err := peerauth.IssueEd25519Token(f.mgmtKey, peerauth.Token{
		Expiry:  expiry,
		WGPub:   wgPub,
		AuthPub: authPub,
	})
	if err != nil {
		t.Fatal(err)
	}
	notBefore := time.Now().Add(-time.Minute)
	notAfter := time.Now().Add(time.Hour)
	if expiry.Before(notAfter) {
		notAfter = expiry
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "netbird-peer-auth"},
		Issuer:       pkix.Name{CommonName: "netbird-peer-auth"},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		ExtraExtensions: []pkix.Extension{{
			Id:    peercert.OIDTokenExtension,
			Value: token,
		}},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, authKey.Public(), authKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

func ctxWithCerts(certs ...*x509.Certificate) context.Context {
	state := tls.ConnectionState{PeerCertificates: certs}
	return peer.NewContext(context.Background(), &peer.Peer{
		AuthInfo: credentials.TLSInfo{State: state},
	})
}

func wgKey(t *testing.T) wgtypes.Key {
	t.Helper()
	k, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	return k.PublicKey()
}

func TestPeerCertRequiredRefusesMissingCertificate(t *testing.T) {
	f := newPeerCertFixture(t, PeerCertRequired)
	if err := f.enforcer(t).Enforce(context.Background(), wgKey(t)); err == nil {
		t.Fatalf("required mode must refuse a peer RPC without a certificate")
	}
}

func TestPeerCertOptionalToleratesMissingCertificate(t *testing.T) {
	f := newPeerCertFixture(t, PeerCertOptional)
	if err := f.enforcer(t).Enforce(context.Background(), wgKey(t)); err != nil {
		t.Fatalf("optional mode must tolerate a missing certificate: %v", err)
	}
}

func TestPeerCertMatchingIdentityPasses(t *testing.T) {
	f := newPeerCertFixture(t, PeerCertRequired)
	key := wgKey(t)
	cert := f.certificate(t, key, time.Now().Add(time.Hour))
	if err := f.enforcer(t).Enforce(ctxWithCerts(cert), key); err != nil {
		t.Fatalf("a certificate for the peer itself must pass: %v", err)
	}
}

func TestPeerCertForAnotherPeerRefused(t *testing.T) {
	f := newPeerCertFixture(t, PeerCertOptional)
	cert := f.certificate(t, wgKey(t), time.Now().Add(time.Hour))
	if err := f.enforcer(t).Enforce(ctxWithCerts(cert), wgKey(t)); err == nil {
		t.Fatalf("a certificate issued for another peer must be refused")
	}
}

func TestPeerCertExpiredTokenRefused(t *testing.T) {
	f := newPeerCertFixture(t, PeerCertOptional)
	key := wgKey(t)
	// force the certificate itself to be expired; the token expiry check is
	// covered by the shared verifier tests
	cert := f.certificate(t, key, time.Now().Add(time.Hour))
	cert.NotAfter = time.Now().Add(-time.Minute)
	if err := f.enforcer(t).Enforce(ctxWithCerts(cert), key); err == nil {
		t.Fatalf("an expired certificate must be refused")
	}
}

func TestPeerCertOffIsNoop(t *testing.T) {
	f := newPeerCertFixture(t, PeerCertOff)
	if e := NewPeerCertEnforcer(f.mode, f.mgmtKey); e != nil {
		t.Fatalf("off mode must not build an enforcer")
	}
}

func TestPeerCertForeignSignerRefused(t *testing.T) {
	f := newPeerCertFixture(t, PeerCertRequired)
	other := newPeerCertFixture(t, PeerCertRequired)
	key := wgKey(t)
	cert := other.certificate(t, key, time.Now().Add(time.Hour))
	if err := f.enforcer(t).Enforce(ctxWithCerts(cert), key); err == nil {
		t.Fatalf("a certificate signed by another management must be refused")
	}
}
