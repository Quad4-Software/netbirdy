package tlspolicy

import (
	"crypto/tls"
	"sync/atomic"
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

// ApplyClientCertificate arranges for cfg to present the registered client
// certificate. It is a no-op when none is registered, so deployments without
// client certificates are unaffected.
func ApplyClientCertificate(cfg *tls.Config) {
	r := clientCertificateReloader.Load()
	if r == nil {
		return
	}
	cfg.GetClientCertificate = r.GetClientCertificate
}
