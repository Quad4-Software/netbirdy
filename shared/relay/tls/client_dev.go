//go:build devcert

package tls

import (
	"crypto/tls"
	"crypto/x509"

	log "github.com/sirupsen/logrus"

	"github.com/netbirdio/netbird/util/embeddedroots"
	"github.com/netbirdio/netbird/util/tlspolicy"
)

func ClientQUICTLSConfig() *tls.Config {
	certPool, err := x509.SystemCertPool()
	if err != nil || certPool == nil {
		log.Debugf("System cert pool not available; falling back to embedded cert, error: %v", err)
		certPool = embeddedroots.Get()
	}

	config := &tls.Config{
		InsecureSkipVerify: true,             // Debug mode allows insecure connections
		NextProtos:         []string{NBalpn}, // Ensure this matches the server's ALPN
		RootCAs:            certPool,
	}
	tlspolicy.ApplyClient(config)
	tlspolicy.ApplyClientCertificate(config)
	return config
}
