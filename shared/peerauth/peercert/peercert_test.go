package peercert

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/netbirdio/netbird/shared/peerauth"
)

type fixture struct {
	mgmtPub  ed25519.PublicKey
	mgmtKey  ed25519.PrivateKey
	authPub  ed25519.PublicKey
	authKey  ed25519.PrivateKey
	token    []byte
	keys     peerauth.TokenKeys
	tokenTTL time.Duration
}

func newFixture(t *testing.T, ttl time.Duration) fixture {
	t.Helper()
	mgmtPub, mgmtKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	authPub, authKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	wgKey, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	token, err := peerauth.IssueEd25519Token(mgmtKey, peerauth.Token{
		Expiry:  time.Now().Add(ttl),
		WGPub:   wgKey.PublicKey(),
		AuthPub: authPub,
	})
	require.NoError(t, err)
	keys, err := peerauth.NewEd25519Keys([]ed25519.PublicKey{mgmtPub})
	require.NoError(t, err)
	return fixture{mgmtPub: mgmtPub, mgmtKey: mgmtKey, authPub: authPub, authKey: authKey, token: token, keys: keys, tokenTTL: ttl}
}

func buildValid(t *testing.T, f fixture) *tls.Certificate {
	t.Helper()
	cert, expiry, err := buildCertificate(f.authKey, f.token, time.Now())
	require.NoError(t, err)
	require.False(t, expiry.IsZero())
	return cert
}

func verify(t *testing.T, cert *tls.Certificate, keys peerauth.TokenKeys) error {
	t.Helper()
	return VerifyPeerCertificate(cert.Certificate, keys, time.Now())
}

func TestVerifyValidCertificate(t *testing.T) {
	f := newFixture(t, 48*time.Hour)
	cert := buildValid(t, f)
	require.NoError(t, verify(t, cert, f.keys))
}

func TestVerifyRejectsWrongManagementKey(t *testing.T) {
	f := newFixture(t, 48*time.Hour)
	cert := buildValid(t, f)
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	otherKeys, err := peerauth.NewEd25519Keys([]ed25519.PublicKey{otherPub})
	require.NoError(t, err)
	require.Error(t, verify(t, cert, otherKeys))
}

func TestVerifyRejectsExpiredToken(t *testing.T) {
	f := newFixture(t, time.Hour)
	cert := buildValid(t, f)
	expired := time.Now().Add(2 * time.Hour)
	err := VerifyPeerCertificate(cert.Certificate, f.keys, expired)
	require.Error(t, err)
}

func TestVerifyRejectsKeyMismatch(t *testing.T) {
	f := newFixture(t, 48*time.Hour)
	// A certificate signed by a different key but carrying the valid token.
	otherPub, otherKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	_ = otherPub
	cert, _, err := buildCertificate(otherKey, mintTokenFor(t, f, otherPub), time.Now())
	require.NoError(t, err)
	// Now swap the extension to the original token binding f.authPub.
	leaf := tamperToken(t, cert, f.token)
	err = VerifyLeafCertificate(leaf, f.keys, time.Now())
	require.ErrorIs(t, err, ErrKeyMismatch)
}

func mintTokenFor(t *testing.T, f fixture, pub ed25519.PublicKey) []byte {
	t.Helper()
	wgKey, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	token, err := peerauth.IssueEd25519Token(f.mgmtKey, peerauth.Token{
		Expiry:  time.Now().Add(48 * time.Hour),
		WGPub:   wgKey.PublicKey(),
		AuthPub: pub,
	})
	require.NoError(t, err)
	return token
}

// tamperToken rewrites the certificate with a different token extension,
// re-signing it with the original key so the self-signature still verifies.
func tamperToken(t *testing.T, cert *tls.Certificate, token []byte) *x509.Certificate {
	t.Helper()
	leaf := cert.Leaf
	tmpl := &x509.Certificate{
		SerialNumber: leaf.SerialNumber,
		Subject:      leaf.Subject,
		Issuer:       leaf.Issuer,
		NotBefore:    leaf.NotBefore,
		NotAfter:     leaf.NotAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		ExtraExtensions: []pkix.Extension{{
			Id:    OIDTokenExtension,
			Value: token,
		}},
	}
	key := cert.PrivateKey.(ed25519.PrivateKey)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	require.NoError(t, err)
	out, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return out
}

func TestVerifyRejectsMissingExtension(t *testing.T) {
	f := newFixture(t, 48*time.Hour)
	cert := buildValid(t, f)
	leaf := cert.Leaf
	tmpl := &x509.Certificate{
		SerialNumber: leaf.SerialNumber,
		Subject:      leaf.Subject,
		Issuer:       leaf.Issuer,
		NotBefore:    leaf.NotBefore,
		NotAfter:     leaf.NotAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	key := cert.PrivateKey.(ed25519.PrivateKey)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	require.NoError(t, err)
	stripped, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	require.ErrorIs(t, VerifyLeafCertificate(stripped, f.keys, time.Now()), ErrNoTokenExtension)
}

func TestVerifyRejectsNonEd25519(t *testing.T) {
	f := newFixture(t, 48*time.Hour)
	cert := buildValid(t, f)
	leaf := cert.Leaf
	// Parse keeps the original algorithm; construct a cert signed by an ECDSA key instead.
	ecKey := mustECDSA(t)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7),
		Subject:      leaf.Subject,
		NotBefore:    leaf.NotBefore,
		NotAfter:     leaf.NotAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		ExtraExtensions: []pkix.Extension{{
			Id:    OIDTokenExtension,
			Value: f.token,
		}},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, ecKey.Public(), ecKey)
	require.NoError(t, err)
	ecCert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	require.ErrorIs(t, VerifyLeafCertificate(ecCert, f.keys, time.Now()), ErrNotEd25519)
}

func TestVerifyRejectsChainOfTwo(t *testing.T) {
	f := newFixture(t, 48*time.Hour)
	cert := buildValid(t, f)
	raw := [][]byte{cert.Certificate[0], cert.Certificate[0]}
	require.ErrorIs(t, VerifyPeerCertificate(raw, f.keys, time.Now()), ErrChainLength)
}

func TestVerifyRejectsExpiredCert(t *testing.T) {
	f := newFixture(t, 48*time.Hour)
	cert := buildValid(t, f)
	later := time.Now().Add(25 * time.Hour)
	// Cert lives 24h; at +25h it is expired even though the token is not.
	err := VerifyPeerCertificate(cert.Certificate, f.keys, later)
	require.Error(t, err)
	require.Contains(t, err.Error(), "expired")
}

func TestProviderRenewalAndTokenChange(t *testing.T) {
	f := newFixture(t, 48*time.Hour)
	p := &Provider{}
	require.NoError(t, p.Update(f.authKey, f.token))
	first, err := p.GetClientCertificate(nil)
	require.NoError(t, err)
	require.NotNil(t, first.Leaf)

	// Same token: same cached certificate.
	again, err := p.GetClientCertificate(nil)
	require.NoError(t, err)
	require.Same(t, first, again)

	// New token: new certificate.
	token2 := mintTokenFor(t, f, f.authPub)
	require.NoError(t, p.Update(f.authKey, token2))
	second, err := p.GetClientCertificate(nil)
	require.NoError(t, err)
	require.NotSame(t, first, second)

	// Empty provider presents no certificate, like a legacy agent.
	p.Clear()
	empty, err := p.GetClientCertificate(nil)
	require.NoError(t, err)
	require.Empty(t, empty.Certificate)
}

func TestProviderRejectsMismatchedKey(t *testing.T) {
	f := newFixture(t, 48*time.Hour)
	_, otherKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	p := &Provider{}
	require.Error(t, p.Update(otherKey, f.token), "the key must match the key the token binds")

	// A rejected update stores nothing, so the provider still presents no
	// certificate, exactly like a legacy agent.
	cert, err := p.GetClientCertificate(nil)
	require.NoError(t, err)
	require.Empty(t, cert.Certificate)
}

func TestProviderConcurrentUse(t *testing.T) {
	f := newFixture(t, 48*time.Hour)
	p := &Provider{}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if err := p.Update(f.authKey, f.token); err != nil {
					t.Error(err)
					return
				}
				if _, err := p.GetClientCertificate(nil); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestCertLifetimeCappedByToken(t *testing.T) {
	f := newFixture(t, 2*time.Hour)
	cert, expiry, err := buildCertificate(f.authKey, f.token, time.Now())
	require.NoError(t, err)
	parsed, err := peerauth.ParseTokenPayload(f.token)
	require.NoError(t, err)
	require.False(t, cert.Leaf.NotAfter.After(parsed.Expiry), "certificate must not outlive the token")
	require.Equal(t, parsed.Expiry.Unix(), expiry.Unix())
}
