// Package peercert turns a peer's Management-signed auth token into a TLS
// client certificate, and verifies such certificates on Signal and Relay.
// The certificate is self-signed with the peer's Ed25519 auth key and carries
// the raw token in a private extension, so a server that knows only the
// Management public keys can authenticate the peer at the TLS layer without
// any certificate authority.
package peercert

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/netbirdio/netbird/shared/peerauth"
)

// OIDTokenExtension identifies the X.509 extension carrying the raw
// Management-signed peer auth token. It hangs off the private enterprise arc
// 1.3.6.1.4.1.99999, a placeholder that is not a registered PEN: the extension
// is only ever consumed by NetBirdy servers, never written into public
// certificates, so no registration is needed. The arc below it (.1.1) is the
// peer auth token within the placeholder's peer authentication branch.
var OIDTokenExtension = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 99999, 1, 1}

// Lifetime and renewal bounds of a peer-auth certificate. The certificate is
// only a transport for the token, so a short lifetime is fine: renewal is
// in-memory and free.
const (
	certLifetime  = 24 * time.Hour
	renewAhead    = time.Hour
	notBeforeSkew = 5 * time.Minute
)

var (
	// ErrNoMaterial means the provider has no token and key yet, so the
	// client simply presents no certificate.
	ErrNoMaterial = errors.New("no peer auth token and key available")
)

// Provider builds and caches the self-signed peer-auth certificate a client
// presents when a server asks for one. It is safe for concurrent use.
type Provider struct {
	mu            sync.Mutex
	authKey       ed25519.PrivateKey
	token         []byte
	cert          *tls.Certificate
	expiry        time.Time
	presentedYet  bool
	noTokenWarned bool
}

// Update stores the token and key the provider certifies. The certificate is
// rebuilt lazily on the next request when the token changed. A key that does
// not match the key the token binds is rejected here rather than stored: the
// mismatch means the pair is desynchronized, and keeping it would either
// produce certificates every server refuses or none at all, so the caller
// learns about it instead of the failure surfacing mid-handshake.
func (p *Provider) Update(authKey ed25519.PrivateKey, token []byte) error {
	if len(authKey) != ed25519.PrivateKeySize {
		return fmt.Errorf("auth key size %d", len(authKey))
	}
	if len(token) == 0 {
		return fmt.Errorf("empty peer auth token")
	}
	if err := validatePair(authKey, token); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if bytes.Equal(p.token, token) {
		return nil
	}
	p.authKey = authKey
	p.token = append([]byte(nil), token...)
	p.cert = nil
	return nil
}

// validatePair confirms the key is the one the token binds, so a certificate
// built from the pair can pass verification.
func validatePair(authKey ed25519.PrivateKey, token []byte) error {
	parsed, err := peerauth.ParseTokenPayload(token)
	if err != nil {
		return fmt.Errorf("parse peer auth token: %w", err)
	}
	pub := authKey.Public().(ed25519.PublicKey)
	if !bytes.Equal(pub, parsed.AuthPub) {
		return errors.New("auth key does not match the key the token binds")
	}
	return nil
}

// Clear drops the material, so the client presents no certificate again.
func (p *Provider) Clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.authKey = nil
	p.token = nil
	p.cert = nil
}

// GetClientCertificate implements tls.Config.GetClientCertificate. With no
// material it returns an empty certificate, which the TLS stack reads as the
// client having no certificate to present, exactly like a legacy agent. A
// certificate generation failure falls back the same way: the server decides
// whether to accept the connection, and the agent never fails the handshake
// over its own certificate machinery.
func (p *Provider) GetClientCertificate(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.authKey == nil || len(p.token) == 0 {
		if !p.noTokenWarned {
			p.noTokenWarned = true
			log.Warnf("server requested a client certificate but no peer auth token is available yet, connecting without one")
		}
		return &tls.Certificate{}, nil
	}
	if p.cert == nil || time.Until(p.expiry) < renewAhead {
		cert, expiry, err := buildCertificate(p.authKey, p.token, time.Now())
		if err != nil {
			log.Errorf("failed to generate the peer auth certificate, connecting without one: %v", err)
			return &tls.Certificate{}, nil
		}
		p.cert = cert
		p.expiry = expiry
	}
	if !p.presentedYet {
		p.presentedYet = true
		log.Infof("presenting the peer auth certificate to the server")
	}
	return p.cert, nil
}

// buildCertificate mints the self-signed certificate. Its validity never
// extends past the token expiry, so an expired token cannot authenticate a
// live-looking certificate.
func buildCertificate(authKey ed25519.PrivateKey, token []byte, now time.Time) (*tls.Certificate, time.Time, error) {
	parsed, err := peerauth.ParseTokenPayload(token)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("parse peer auth token: %w", err)
	}
	pub := authKey.Public().(ed25519.PublicKey)
	if !bytes.Equal(pub, parsed.AuthPub) {
		return nil, time.Time{}, errors.New("auth key does not match the key the token binds")
	}

	notBefore := now.Add(-notBeforeSkew)
	notAfter := now.Add(certLifetime)
	if parsed.Expiry.Before(notAfter) {
		notAfter = parsed.Expiry
	}
	if !notBefore.Before(notAfter) {
		return nil, time.Time{}, errors.New("peer auth token is expired")
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, time.Time{}, err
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
			Id:       OIDTokenExtension,
			Critical: false,
			Value:    token,
		}},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, authKey.Public(), authKey)
	if err != nil {
		return nil, time.Time{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, time.Time{}, err
	}
	return &tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  authKey,
		Leaf:        leaf,
	}, notAfter, nil
}

// Shared is the process-wide provider the signal and relay clients feed with
// the peer's token and auth key. One daemon has one identity, so a single
// provider serves every connection.
var Shared = &Provider{}
