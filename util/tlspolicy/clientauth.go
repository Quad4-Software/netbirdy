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
	default:
		return "", fmt.Errorf("invalid client certificate mode %q: must be off, request, or require", value)
	}
}

// ClientCertOptions configures client certificate verification on a server.
type ClientCertOptions struct {
	// CAFile is a PEM bundle of certificate authorities allowed to sign client certificates.
	CAFile string
	// CRLFile is an optional PEM or DER CRL; revoked certificates are refused.
	CRLFile string
	// Mode selects off, request, or require.
	Mode ClientCertMode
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

// ConfigureClientAuth arranges client certificate verification on cfg through
// GetConfigForClient. It refuses to start in require mode when the CA file or
// a configured CRL cannot be read. In request mode a bad file is logged and
// client verification stays inactive until the file becomes readable.
func ConfigureClientAuth(cfg *tls.Config, opts ClientCertOptions) (*ClientCertWatcher, error) {
	mode := opts.Mode
	if mode == "" {
		mode = ClientCertOff
	}
	if mode == ClientCertOff {
		return nil, nil //nolint:nilnil // off: no watcher needed
	}
	if opts.CAFile == "" {
		return nil, fmt.Errorf("client certificate mode %s requires a CA file", mode)
	}

	w := &ClientCertWatcher{caFile: opts.CAFile, crlFile: opts.CRLFile, mode: mode}
	if err := w.reload(); err != nil {
		if mode == ClientCertRequire {
			return nil, fmt.Errorf("client CA configuration: %w", err)
		}
		log.Errorf("client CA configuration not usable yet: %v", err)
	}

	base := cfg
	cfg.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		w.maybeReload()
		w.mu.Lock()
		defer w.mu.Unlock()
		if !w.loaded {
			if w.mode == ClientCertRequire {
				return nil, fmt.Errorf("client CA configuration is not usable")
			}
			return nil, nil //nolint:nilnil // request mode: serve without client verification
		}
		clone := base.Clone()
		clone.GetConfigForClient = nil
		clone.ClientCAs = w.pool
		clone.ClientAuth = tls.VerifyClientCertIfGiven
		if w.mode == ClientCertRequire {
			clone.ClientAuth = tls.RequireAndVerifyClientCert
		}
		serials := w.serials
		clone.VerifyPeerCertificate = func(rawCerts [][]byte, verifiedChains [][]*x509.Certificate) error {
			return verifyClientCertificate(rawCerts, serials)
		}
		return clone, nil
	}
	return w, nil
}

// verifyClientCertificate applies the checks the standard verification does
// not cover: weak keys, SHA-1 signatures, and revocation. Expiry, validity
// window, chain, and ExtKeyUsageClientAuth are already enforced by the TLS
// stack before this callback runs.
func verifyClientCertificate(rawCerts [][]byte, revoked map[string]struct{}) error {
	if len(rawCerts) == 0 {
		return nil
	}
	leaf, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return fmt.Errorf("parse client certificate: %w", err)
	}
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
