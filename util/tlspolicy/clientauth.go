package tlspolicy

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/netbirdio/netbird/shared/peerauth"
	"github.com/netbirdio/netbird/shared/peerauth/peercert"
)

// ClientCertMode selects how a server treats client certificates.
type ClientCertMode string

const (
	// ClientCertOff disables client certificate authentication.
	ClientCertOff ClientCertMode = "off"
	// ClientCertRequest verifies a client certificate when one is presented.
	ClientCertRequest ClientCertMode = "request"
	// ClientCertRequire refuses clients without a valid certificate.
	ClientCertRequire ClientCertMode = "require"
	// ClientCertPeerAuth requires a self-signed peer-auth certificate: no CA,
	// the Management-signed token inside the certificate authenticates the peer.
	ClientCertPeerAuth ClientCertMode = "peer-auth"
	// ClientCertPeerAuthOrCA requires a client certificate that is either a
	// valid peer-auth certificate or signed by the configured CA.
	ClientCertPeerAuthOrCA ClientCertMode = "peer-auth-or-ca"
	// ClientCertPeerAuthOptional verifies and binds a peer-auth certificate
	// when one is presented but accepts its absence, so legacy clients keep
	// connecting while the fleet migrates. A presented but invalid certificate
	// is never accepted.
	ClientCertPeerAuthOptional ClientCertMode = "peer-auth-optional"
)

// ParseClientCertMode parses the user-facing client certificate mode.
func ParseClientCertMode(value string) (ClientCertMode, error) {
	switch ClientCertMode(value) {
	case "", ClientCertOff:
		return ClientCertOff, nil
	case ClientCertRequest:
		return ClientCertRequest, nil
	case ClientCertRequire:
		return ClientCertRequire, nil
	case ClientCertPeerAuth:
		return ClientCertPeerAuth, nil
	case ClientCertPeerAuthOrCA:
		return ClientCertPeerAuthOrCA, nil
	case ClientCertPeerAuthOptional:
		return ClientCertPeerAuthOptional, nil
	default:
		return "", fmt.Errorf("invalid client certificate mode %q: must be off, request, require, peer-auth, peer-auth-or-ca, or peer-auth-optional", value)
	}
}

// ClientCertOptions configures client certificate verification on a server.
type ClientCertOptions struct {
	// CAFile is a PEM bundle of certificate authorities allowed to sign client certificates.
	CAFile string
	// CRLFile is an optional PEM or DER CRL; revoked certificates are refused.
	CRLFile string
	// Mode selects off, request, require, peer-auth, or peer-auth-or-ca.
	Mode ClientCertMode
	// PeerAuthKeys are the Management token keys peer-auth certificates are
	// verified with. Modes peer-auth and peer-auth-or-ca refuse to configure
	// without them.
	PeerAuthKeys peerauth.TokenKeys
	// OnAuthResult, when set, is called once per TLS handshake with the
	// outcome class, so servers can meter how many clients still connect
	// without a certificate before verification is enforced. It must be
	// cheap and non-blocking; it runs inside the handshake.
	OnAuthResult func(AuthResult)
}

// ClientCertWatcher watches the CA and CRL files and reloads them when their
// modification time changes. When a reload fails the last good state stays in
// effect, so a half-written file never weakens verification.
type ClientCertWatcher struct {
	mu      sync.Mutex
	caFile  string
	crlFile string
	mode    ClientCertMode

	caMtime  time.Time
	crlMtime time.Time
	pool     *x509.CertPool
	serials  map[string]struct{}
	loaded   bool
}

// AuthResult classifies the client certificate outcome of one handshake.
type AuthResult string

const (
	// AuthResultCertificateValid is a handshake where a presented certificate
	// verified.
	AuthResultCertificateValid AuthResult = "certificate_valid"
	// AuthResultCertificateInvalid is a handshake where a presented
	// certificate failed verification. The handshake is refused either way;
	// the counter exists so operators see attack or misconfiguration volume.
	AuthResultCertificateInvalid AuthResult = "certificate_invalid"
	// AuthResultNoCertificate is a handshake where the client presented no
	// certificate in a mode that tolerates its absence.
	AuthResultNoCertificate AuthResult = "no_certificate"
)

// ConfigureClientAuth arranges client certificate verification on cfg through
// GetConfigForClient. It refuses to start in require mode when the CA file or
// a configured CRL cannot be read, and refuses every peer-auth mode without
// valid Management token keys. Session tickets are disabled on client-auth
// listeners so verification cannot be skipped by resuming a session.
func ConfigureClientAuth(cfg *tls.Config, opts ClientCertOptions) (*ClientCertWatcher, error) {
	mode := opts.Mode
	if mode == "" {
		mode = ClientCertOff
	}
	if mode == ClientCertOff {
		return nil, nil //nolint:nilnil // off: no watcher needed
	}

	peerAuth := mode == ClientCertPeerAuth || mode == ClientCertPeerAuthOrCA || mode == ClientCertPeerAuthOptional
	if peerAuth {
		if err := opts.PeerAuthKeys.Validate(); err != nil {
			return nil, fmt.Errorf("client certificate mode %s requires valid Management public keys (--peer-auth-public-keys): %w", mode, err)
		}
	}
	if mode == ClientCertRequest || mode == ClientCertRequire {
		if opts.CAFile == "" {
			return nil, fmt.Errorf("client certificate mode %s requires a CA file", mode)
		}
	}

	var w *ClientCertWatcher
	if opts.CAFile != "" {
		w = &ClientCertWatcher{caFile: opts.CAFile, crlFile: opts.CRLFile, mode: mode}
		if err := w.reload(); err != nil {
			if mode == ClientCertRequire {
				return nil, fmt.Errorf("client CA configuration: %w", err)
			}
			log.Errorf("client CA configuration not usable yet: %v", err)
		}
	}

	keys := opts.PeerAuthKeys
	report := opts.OnAuthResult
	if report == nil {
		report = func(AuthResult) {}
	}
	base := cfg
	cfg.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		if w != nil {
			w.maybeReload()
		}
		clone := base.Clone()
		clone.GetConfigForClient = nil
		clone.SessionTicketsDisabled = true

		switch mode {
		case ClientCertRequest, ClientCertRequire:
			if w == nil || !w.isLoaded() {
				if mode == ClientCertRequire {
					return nil, fmt.Errorf("client CA configuration is not usable")
				}
				return nil, nil //nolint:nilnil // request mode: serve without client verification
			}
			clone.ClientCAs = w.certPool()
			clone.ClientAuth = tls.VerifyClientCertIfGiven
			if mode == ClientCertRequire {
				clone.ClientAuth = tls.RequireAndVerifyClientCert
			}
			clone.VerifyConnection = func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					report(AuthResultNoCertificate)
					return nil
				}
				err := verifyCAClientCertificates(cs.PeerCertificates, w.revokedSerials())
				report(classifyVerifyOutcome(err))
				return err
			}
		case ClientCertPeerAuth:
			clone.ClientAuth = tls.RequireAnyClientCert
			clone.VerifyConnection = func(cs tls.ConnectionState) error {
				err := verifyPeerAuthCertificates(cs.PeerCertificates, keys)
				report(classifyVerifyOutcome(err))
				return err
			}
		case ClientCertPeerAuthOptional:
			clone.ClientAuth = tls.RequestClientCert
			clone.VerifyConnection = func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					report(AuthResultNoCertificate)
					return nil
				}
				err := verifyPeerAuthCertificates(cs.PeerCertificates, keys)
				report(classifyVerifyOutcome(err))
				return err
			}
		case ClientCertPeerAuthOrCA:
			clone.ClientAuth = tls.RequireAnyClientCert
			if w != nil && w.isLoaded() {
				clone.ClientCAs = w.certPool()
			}
			clone.VerifyConnection = func(cs tls.ConnectionState) error {
				var pool *x509.CertPool
				var serials map[string]struct{}
				if w != nil && w.isLoaded() {
					pool = w.certPool()
					serials = w.revokedSerials()
				}
				err := verifyPeerAuthOrCA(cs.PeerCertificates, keys, pool, serials)
				report(classifyVerifyOutcome(err))
				return err
			}
		}
		return clone, nil
	}
	return w, nil
}

// classifyVerifyOutcome maps a verification error onto the auth result
// classes: absence of error means the presented certificate verified.
func classifyVerifyOutcome(err error) AuthResult {
	if err == nil {
		return AuthResultCertificateValid
	}
	return AuthResultCertificateInvalid
}

// verifyPeerAuthCertificates authenticates the presented chain as a peer-auth
// certificate: exactly one self-signed Ed25519 certificate with a valid token.
func verifyPeerAuthCertificates(chain []*x509.Certificate, keys peerauth.TokenKeys) error {
	raw := make([][]byte, len(chain))
	for i, c := range chain {
		raw[i] = c.Raw
	}
	return peercert.VerifyPeerCertificate(raw, keys, time.Now())
}

// verifyPeerAuthOrCA accepts a chain that is either a valid peer-auth
// certificate or a valid CA-signed client certificate.
func verifyPeerAuthOrCA(chain []*x509.Certificate, keys peerauth.TokenKeys, pool *x509.CertPool, revoked map[string]struct{}) error {
	if err := verifyPeerAuthCertificates(chain, keys); err == nil {
		return nil
	}
	if pool == nil {
		return fmt.Errorf("client certificate is neither a valid peer auth certificate nor CA-signed")
	}
	if err := verifyChainAgainstCA(chain, pool); err != nil {
		return fmt.Errorf("client certificate is neither a valid peer auth certificate nor CA-signed: %w", err)
	}
	return verifyCAClientCertificates(chain, revoked)
}

// verifyChainAgainstCA validates the chain the way the TLS stack would,
// because RequireAnyClientCert does no chain verification itself.
func verifyChainAgainstCA(chain []*x509.Certificate, pool *x509.CertPool) error {
	if len(chain) == 0 {
		return fmt.Errorf("client presented no certificate")
	}
	intermediates := x509.NewCertPool()
	for _, c := range chain[1:] {
		intermediates.AddCert(c)
	}
	if _, err := chain[0].Verify(x509.VerifyOptions{
		Roots:         pool,
		Intermediates: intermediates,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		return fmt.Errorf("verify client certificate chain: %w", err)
	}
	return nil
}

// verifyCAClientCertificates applies the checks the standard verification
// does not cover: weak keys, SHA-1 signatures, and revocation. Expiry,
// validity window, chain, and ExtKeyUsageClientAuth are enforced by the TLS
// stack or by verifyChainAgainstCA before this runs.
func verifyCAClientCertificates(chain []*x509.Certificate, revoked map[string]struct{}) error {
	if len(chain) == 0 {
		return nil
	}
	leaf := chain[0]
	if err := CheckCertificateStrength(leaf); err != nil {
		return err
	}
	if _, ok := revoked[leaf.SerialNumber.String()]; ok {
		return fmt.Errorf("client certificate is revoked")
	}
	return nil
}

// CheckCertificateStrength refuses weak keys and SHA-1 signatures.
func CheckCertificateStrength(cert *x509.Certificate) error {
	switch pub := cert.PublicKey.(type) {
	case *rsa.PublicKey:
		if pub.N.BitLen() < 2048 {
			return fmt.Errorf("client certificate RSA key is %d bits, need at least 2048", pub.N.BitLen())
		}
	case *ecdsa.PublicKey:
		if pub.Curve.Params().BitSize < 256 {
			return fmt.Errorf("client certificate ECDSA curve is too small")
		}
	}
	switch cert.SignatureAlgorithm {
	case x509.SHA1WithRSA, x509.DSAWithSHA1, x509.ECDSAWithSHA1:
		return fmt.Errorf("client certificate uses a SHA-1 signature")
	}
	return nil
}

// isLoaded reports whether the watcher holds a usable configuration.
func (w *ClientCertWatcher) isLoaded() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.loaded
}

// certPool returns the current CA pool.
func (w *ClientCertWatcher) certPool() *x509.CertPool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pool
}

// revokedSerials returns the current revoked serial set.
func (w *ClientCertWatcher) revokedSerials() map[string]struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.serials
}

// maybeReload reloads when a file mtime changed since the last load.
func (w *ClientCertWatcher) maybeReload() {
	w.mu.Lock()
	need := w.fileChangedLocked(w.caFile, w.caMtime) ||
		(w.crlFile != "" && w.fileChangedLocked(w.crlFile, w.crlMtime)) ||
		!w.loaded
	w.mu.Unlock()
	if !need {
		return
	}
	if err := w.reload(); err != nil {
		log.Errorf("keeping previous client CA configuration, reload failed: %v", err)
	}
}

func (w *ClientCertWatcher) fileChangedLocked(path string, mtime time.Time) bool {
	info, err := os.Stat(path)
	if err != nil {
		return true
	}
	return !info.ModTime().Equal(mtime)
}

// reload parses both files and swaps the state atomically.
func (w *ClientCertWatcher) reload() error {
	pool, caMtime, err := loadCertPool(w.caFile)
	if err != nil {
		return err
	}
	var serials map[string]struct{}
	var crlMtime time.Time
	if w.crlFile != "" {
		serials, crlMtime, err = loadRevokedSerials(w.crlFile)
		if err != nil {
			return fmt.Errorf("load CRL: %w", err)
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.pool = pool
	w.serials = serials
	w.caMtime = caMtime
	w.crlMtime = crlMtime
	w.loaded = true
	return nil
}

func loadCertPool(path string) (*x509.CertPool, time.Time, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("stat client CA file: %w", err)
	}
	pemBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("read client CA file: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return nil, time.Time{}, fmt.Errorf("client CA file %s holds no certificates", path)
	}
	return pool, info.ModTime(), nil
}

func loadRevokedSerials(path string) (map[string]struct{}, time.Time, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	serials := make(map[string]struct{})
	parsed := 0
	rest := data
	for len(rest) > 0 {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "X509 CRL" {
			continue
		}
		if err := collectCRLSerials(block.Bytes, serials); err != nil {
			return nil, time.Time{}, err
		}
		parsed++
	}
	if parsed == 0 {
		if err := collectCRLSerials(data, serials); err != nil {
			return nil, time.Time{}, fmt.Errorf("parse CRL %s: %w", path, err)
		}
	}
	return serials, info.ModTime(), nil
}

func collectCRLSerials(der []byte, serials map[string]struct{}) error {
	crl, err := x509.ParseRevocationList(der)
	if err != nil {
		return err
	}
	for _, entry := range crl.RevokedCertificateEntries {
		serials[entry.SerialNumber.String()] = struct{}{}
	}
	return nil
}
