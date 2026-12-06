package peercert

import (
	"crypto/ed25519"
	"crypto/subtle"
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	"github.com/netbirdio/netbird/shared/peerauth"
)

var (
	// ErrChainLength means the client sent more than the single self-signed
	// certificate peer authentication allows.
	ErrChainLength = errors.New("peer auth certificates are self-signed and standalone")
	// ErrNotEd25519 means the certificate key is not the Ed25519 key peer
	// authentication requires.
	ErrNotEd25519 = errors.New("peer auth certificate key must be Ed25519")
	// ErrSelfSigned means the certificate is not signed by its own key.
	ErrSelfSigned = errors.New("peer auth certificate is not self-signed")
	// ErrNoTokenExtension means the token extension is missing.
	ErrNoTokenExtension = errors.New("peer auth certificate carries no token extension")
	// ErrKeyMismatch means the certificate key is not the key the token binds.
	ErrKeyMismatch = errors.New("peer auth certificate key does not match the token")
)

// VerifyPeerCertificate authenticates a peer-auth client certificate chain
// against the Management token keys. Every check fails closed: any parse
// error, mismatch, or unknown shape refuses the certificate.
func VerifyPeerCertificate(rawCerts [][]byte, keys peerauth.TokenKeys, now time.Time) error {
	if err := keys.Validate(); err != nil {
		return err
	}
	if len(rawCerts) != 1 {
		return fmt.Errorf("chain of %d certificates: %w", len(rawCerts), ErrChainLength)
	}
	leaf, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return fmt.Errorf("parse peer auth certificate: %w", err)
	}
	return VerifyLeafCertificate(leaf, keys, now)
}

// VerifyLeafCertificate authenticates an already parsed peer-auth certificate.
func VerifyLeafCertificate(leaf *x509.Certificate, keys peerauth.TokenKeys, now time.Time) error {
	pub, ok := leaf.PublicKey.(ed25519.PublicKey)
	if !ok {
		return ErrNotEd25519
	}
	if !now.Before(leaf.NotAfter) {
		return fmt.Errorf("peer auth certificate expired at %s", leaf.NotAfter)
	}
	if now.Before(leaf.NotBefore) {
		return fmt.Errorf("peer auth certificate not valid before %s", leaf.NotBefore)
	}
	if err := leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature); err != nil {
		return fmt.Errorf("%w: %v", ErrSelfSigned, err)
	}
	if !hasClientAuth(leaf) {
		return errors.New("peer auth certificate lacks the client authentication extended key usage")
	}

	token := tokenExtension(leaf)
	if token == nil {
		return ErrNoTokenExtension
	}
	parsed, err := peerauth.VerifyToken(token, keys, now)
	if err != nil {
		return fmt.Errorf("peer auth token: %w", err)
	}
	if subtle.ConstantTimeCompare(pub, parsed.AuthPub) != 1 {
		return ErrKeyMismatch
	}
	if leaf.NotAfter.After(parsed.Expiry) {
		return errors.New("peer auth certificate outlives its token")
	}
	return nil
}

func hasClientAuth(leaf *x509.Certificate) bool {
	for _, eku := range leaf.ExtKeyUsage {
		if eku == x509.ExtKeyUsageClientAuth {
			return true
		}
	}
	return false
}

func tokenExtension(leaf *x509.Certificate) []byte {
	for _, ext := range leaf.Extensions {
		if ext.Id.Equal(OIDTokenExtension) {
			return ext.Value
		}
	}
	return nil
}

// TokenFromCertificate extracts and verifies the peer auth token of an
// already presented certificate, returning the token whose WireGuard key the
// certificate binds. The full certificate verification runs again rather than
// trusting any outer layer, so the result never depends on how the connection
// was terminated.
func TokenFromCertificate(leaf *x509.Certificate, keys peerauth.TokenKeys, now time.Time) (*peerauth.Token, error) {
	if err := VerifyLeafCertificate(leaf, keys, now); err != nil {
		return nil, err
	}
	parsed, err := peerauth.VerifyToken(tokenExtension(leaf), keys, now)
	if err != nil {
		return nil, fmt.Errorf("peer auth token: %w", err)
	}
	return parsed, nil
}
