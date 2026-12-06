package server

import (
	"crypto/ed25519"
	"crypto/tls"

	log "github.com/sirupsen/logrus"

	nbconfig "github.com/netbirdio/netbird/management/internals/server/config"
	nbgrpc "github.com/netbirdio/netbird/management/internals/shared/grpc"
	"github.com/netbirdio/netbird/shared/peerauth"
	"github.com/netbirdio/netbird/util/tlspolicy"
)

// resolvePeerCertMode reads the configured mode and falls back to the
// default: optional when management holds the peer-auth signing key, off
// otherwise. An unparseable mode fails closed to off with an error log rather
// than silently widening acceptance.
func resolvePeerCertMode(cfg *nbconfig.Config) nbgrpc.PeerCertMode {
	configured := ""
	signingKeyFile := ""
	if cfg != nil {
		signingKeyFile = cfg.PeerAuth.SigningKeyFile
		if cfg.HttpConfig != nil {
			configured = cfg.HttpConfig.PeerCertMode
		}
	}
	switch nbgrpc.PeerCertMode(configured) {
	case nbgrpc.PeerCertOff:
		return nbgrpc.PeerCertOff
	case nbgrpc.PeerCertOptional:
		return nbgrpc.PeerCertOptional
	case nbgrpc.PeerCertRequired:
		return nbgrpc.PeerCertRequired
	case "":
		if signingKeyFile != "" {
			return nbgrpc.PeerCertOptional
		}
		return nbgrpc.PeerCertOff
	default:
		log.Errorf("unknown peer cert mode %q, refusing to verify anything (off)", configured)
		return nbgrpc.PeerCertOff
	}
}

// peerCertEnforcer builds the RPC-layer identity check for the management
// server, nil when the mode is off or the signing key cannot be read. The key
// file failing here is not fatal: the token issuer already fails startup for
// a broken key file, so reaching this point with an unreadable key means the
// issuer never started either.
func (s *BaseServer) peerCertEnforcer() *nbgrpc.PeerCertEnforcer {
	mode := resolvePeerCertMode(s.Config)
	if mode == nbgrpc.PeerCertOff {
		return nil
	}
	if s.Config.PeerAuth.SigningKeyFile == "" {
		log.Errorf("peer cert mode %s without a peer-auth signing key has nothing to verify with, disabling", mode)
		return nil
	}
	key, err := peerauth.LoadSigningKeyFile(s.Config.PeerAuth.SigningKeyFile)
	if err != nil {
		log.Errorf("cannot load the peer-auth signing key for peer cert mode %s, disabling: %v", mode, err)
		return nil
	}
	enforcer := nbgrpc.NewPeerCertEnforcer(mode, key)
	if enforcer != nil {
		log.Infof("management peer certificate mode: %s", mode)
		if mode == nbgrpc.PeerCertRequired {
			log.Infof("peer cert mode required only applies to connections terminating TLS on this listener; a reverse proxy stripping client certificates makes every peer RPC fail closed")
		}
	}
	return enforcer
}

// configurePeerCertTLS arranges peer-auth client certificate verification on
// the management TLS config. The TLS layer always uses the optional mode,
// even when required is configured: enrolment RPCs must stay reachable
// without a certificate, so the required enforcement lives at the RPC layer.
func (s *BaseServer) configurePeerCertTLS(tlsConfig *tls.Config) {
	mode := resolvePeerCertMode(s.Config)
	if mode == nbgrpc.PeerCertOff || s.Config.PeerAuth.SigningKeyFile == "" {
		return
	}
	key, err := peerauth.LoadSigningKeyFile(s.Config.PeerAuth.SigningKeyFile)
	if err != nil {
		return
	}
	pub, ok := key.Public().(ed25519.PublicKey)
	if !ok {
		return
	}
	keys, err := peerauth.NewEd25519Keys([]ed25519.PublicKey{pub})
	if err != nil {
		return
	}
	if _, err := tlspolicy.ConfigureClientAuth(tlsConfig, tlspolicy.ClientCertOptions{
		Mode:         tlspolicy.ClientCertPeerAuthOptional,
		PeerAuthKeys: keys,
	}); err != nil {
		log.Errorf("cannot configure peer certificate verification: %v", err)
	}
}
