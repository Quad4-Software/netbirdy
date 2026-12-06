package grpc

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"errors"
	"time"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"

	log "github.com/sirupsen/logrus"

	"github.com/netbirdio/netbird/shared/peerauth"
	"github.com/netbirdio/netbird/shared/peerauth/peercert"
)

// PeerCertMode selects how the management gRPC listener treats peer-auth
// client certificates.
type PeerCertMode string

const (
	// PeerCertOff ignores client certificates entirely.
	PeerCertOff PeerCertMode = "off"
	// PeerCertOptional verifies a presented certificate and binds it to the
	// peer identity, tolerating absence.
	PeerCertOptional PeerCertMode = "optional"
	// PeerCertRequired refuses peer RPCs that arrive without a valid
	// certificate. Enrolment RPCs stay open: a peer cannot hold a certificate
	// before its first login.
	PeerCertRequired PeerCertMode = "required"
)

// peerCertEnforcer binds the peer-auth certificate of a connection to the
// peer identity of an RPC. Verification reruns in full rather than trusting
// the TLS layer, so termination details never change the outcome.
// PeerCertEnforcer binds peer certificates to RPC peer identities.
type PeerCertEnforcer struct {
	mode PeerCertMode
	keys peerauth.TokenKeys
}

// NewPeerCertEnforcer builds the enforcer, nil in off mode or without usable
// keys, because there is nothing to verify against then.
func NewPeerCertEnforcer(mode PeerCertMode, signingKey ed25519.PrivateKey) *PeerCertEnforcer {
	if mode == "" || mode == PeerCertOff {
		return nil
	}
	pub, ok := signingKey.Public().(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		log.Errorf("peer cert mode %s without a valid signing key is ignored", mode)
		return nil
	}
	keys, err := peerauth.NewEd25519Keys([]ed25519.PublicKey{pub})
	if err != nil {
		log.Errorf("peer cert mode %s without valid keys is ignored: %v", mode, err)
		return nil
	}
	return &PeerCertEnforcer{
		mode: mode,
		keys: keys,
	}
}

func errNoPeerCertRequired() error {
	return errors.New("a peer authentication certificate is required")
}

func errPeerCertIdentity() error {
	return errors.New("the peer authentication certificate belongs to a different peer")
}

// tlsPeerCertificates returns the client certificates of the connection, nil
// when TLS is terminated elsewhere or the client presented none.
func tlsPeerCertificates(ctx context.Context) []*x509.Certificate {
	p, ok := peer.FromContext(ctx)
	if !ok || p.AuthInfo == nil {
		return nil
	}
	tlsInfo, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok {
		return nil
	}
	return tlsInfo.State.PeerCertificates
}

// enforce binds the connection's client certificate to peerKey. Fail closed
// on every doubt: a certificate that does not verify, a token whose WireGuard
// key is not the RPC peer, or a missing certificate in required mode.
func (e *PeerCertEnforcer) Enforce(ctx context.Context, peerKey wgtypes.Key) error {
	if e == nil {
		return nil
	}
	certs := tlsPeerCertificates(ctx)
	if len(certs) == 0 {
		if e.mode == PeerCertRequired {
			return errNoPeerCertRequired()
		}
		return nil
	}
	token, err := peercert.TokenFromCertificate(certs[0], e.keys, time.Now())
	if err != nil {
		log.Debugf("refused peer auth certificate on management RPC: %v", err)
		return errPeerCertIdentity()
	}
	if token.WGPub != peerKey {
		return errPeerCertIdentity()
	}
	return nil
}
