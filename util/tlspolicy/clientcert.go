package tlspolicy

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

// ClientCertificateReloader loads a client certificate and key from disk and
// reloads them when either file changes, so certificate renewal does not need
// a daemon restart.
type ClientCertificateReloader struct {
	certFile string
	keyFile  string

	mu        sync.Mutex
	cert      *tls.Certificate
	certMtime time.Time
	keyMtime  time.Time
	loaded    bool
	expiryLog time.Time
}

// NewClientCertificateReloader validates the key file permissions and loads
// the pair. It fails when the files are missing, unusable, or insecurely
// permissioned: presenting a certificate is always an explicit opt-in.
func NewClientCertificateReloader(certFile, keyFile string) (*ClientCertificateReloader, error) {
	if certFile == "" || keyFile == "" {
		return nil, fmt.Errorf("both client certificate and key files are required")
	}
	r := &ClientCertificateReloader{certFile: certFile, keyFile: keyFile}
	if err := r.reload(); err != nil {
		return nil, err
	}
	return r, nil
}

// GetClientCertificate implements tls.Config.GetClientCertificate.
func (r *ClientCertificateReloader) GetClientCertificate(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	if err := r.reload(); err != nil {
		r.mu.Lock()
		fallback := r.cert
		r.mu.Unlock()
		if fallback != nil {
			log.Errorf("keeping previous client certificate, reload failed: %v", err)
			return fallback, nil
		}
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cert == nil {
		return nil, fmt.Errorf("client certificate %s is not loaded", r.certFile)
	}
	return r.cert, nil
}

// Leaf returns the currently loaded leaf certificate for status display, or
// nil when nothing is loaded yet.
func (r *ClientCertificateReloader) Leaf() *x509.Certificate {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cert == nil || r.cert.Leaf == nil {
		return nil
	}
	return r.cert.Leaf
}

func (r *ClientCertificateReloader) reload() error {
	certInfo, err := statCertFile(r.certFile)
	if err != nil {
		return fmt.Errorf("client certificate file: %w", err)
	}
	keyInfo, err := statSecureKeyFile(r.keyFile)
	if err != nil {
		return fmt.Errorf("client key file: %w", err)
	}

	r.mu.Lock()
	unchanged := r.loaded && certInfo.ModTime().Equal(r.certMtime) && keyInfo.ModTime().Equal(r.keyMtime)
	r.mu.Unlock()
	if unchanged {
		return nil
	}

	cert, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return fmt.Errorf("load client certificate: %w", err)
	}
	if cert.Leaf == nil {
		leaf, lerr := x509.ParseCertificate(cert.Certificate[0])
		if lerr != nil {
			return fmt.Errorf("parse client certificate leaf: %w", lerr)
		}
		cert.Leaf = leaf
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cert = &cert
	r.certMtime = certInfo.ModTime()
	r.keyMtime = keyInfo.ModTime()
	r.loaded = true
	if time.Until(cert.Leaf.NotAfter) < 14*24*time.Hour && time.Since(r.expiryLog) > 24*time.Hour {
		r.expiryLog = time.Now()
		log.Warnf("client certificate expires at %s", cert.Leaf.NotAfter.Format(time.RFC3339))
	}
	return nil
}
