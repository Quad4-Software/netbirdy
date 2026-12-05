package tlspolicy

import (
	"crypto/tls"
	"sync/atomic"

	"github.com/netbirdio/netbird/shared/peerauth/peercert"
)

// clientCertificateReloader is the process-wide client certificate source the
// daemon registers when certificate authentication is configured. Clients in
// shared packages cannot import the daemon configuration, so the daemon hands
// the reloader to this package once at startup.
var clientCertificateReloader atomic.Pointer[ClientCertificateReloader]

// SetClientCertificateReloader registers the process-wide reloader. Passing
// nil disables client certificates again.
func SetClientCertificateReloader(r *ClientCertificateReloader) {
	clientCertificateReloader.Store(r)
}

// ClientCertificateReloaderForProcess returns the registered reloader, or nil.
func ClientCertificateReloaderForProcess() *ClientCertificateReloader {
	return clientCertificateReloader.Load()
}

// ApplyClientCertificate arranges for cfg to present a client certificate
// when the server asks for one. A configured certificate (environment or MDM)
// takes precedence; otherwise the peer-auth certificate is presented when the
// peer holds a token, and a client with neither presents nothing, exactly
// like a legacy agent. The sources are resolved at handshake time because the
// token only exists after the first management sync.
func ApplyClientCertificate(cfg *tls.Config) {
	cfg.GetClientCertificate = func(info *tls.CertificateRequestInfo) (*tls.Certificate, error) {
		if r := clientCertificateReloader.Load(); r != nil {
			return r.GetClientCertificate(info)
		}
		return peercert.Shared.GetClientCertificate(info)
	}
}
