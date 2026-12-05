// Package clientcert resolves the daemon's TLS client certificate
// configuration from daemon-side sources only: MDM policy keys and the
// process environment. The paths never come from the profile config or a
// daemon RPC, because the daemon reads the files as root.
package clientcert

import (
	"fmt"
	"os"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/netbirdio/netbird/client/mdm"
	"github.com/netbirdio/netbird/util/tlspolicy"
)

const (
	// EnvClientCertFile is the environment variable with the PEM client certificate path.
	EnvClientCertFile = "NB_CLIENT_CERT_FILE"
	// EnvClientKeyFile is the environment variable with the PEM client key path.
	EnvClientKeyFile = "NB_CLIENT_KEY_FILE"
)

var mu sync.Mutex

// Configure resolves the certificate and key paths, builds the reloading
// certificate source, and registers it process-wide for the management,
// signal, and relay clients. MDM policy wins over the environment. With no
// configuration the process-wide source is cleared and the function is a
// no-op.
func Configure(policy *mdm.Policy) error {
	mu.Lock()
	defer mu.Unlock()

	certFile, keyFile := resolve(policy)
	if certFile == "" && keyFile == "" {
		tlspolicy.SetClientCertificateReloader(nil)
		return nil
	}
	if certFile == "" || keyFile == "" {
		return fmt.Errorf("client certificate authentication needs both certificate and key files, got certificate %q key %q", certFile, keyFile)
	}

	reloader, err := tlspolicy.NewClientCertificateReloader(certFile, keyFile)
	if err != nil {
		return err
	}
	tlspolicy.SetClientCertificateReloader(reloader)
	if leaf := reloader.Leaf(); leaf != nil {
		if remaining := time.Until(leaf.NotAfter); remaining < 14*24*time.Hour {
			log.Warnf("client certificate for %s expires in %s", leaf.Subject.CommonName, remaining.Round(time.Hour))
		}
	}
	log.Infof("presenting client certificate from %s when servers ask for one", certFile)
	return nil
}

// resolve picks the MDM values first, then the environment.
func resolve(policy *mdm.Policy) (certFile, keyFile string) {
	if policy != nil {
		certFile, _ = policy.GetString(mdm.KeyClientCertFile)
		keyFile, _ = policy.GetString(mdm.KeyClientCertKeyFile)
	}
	if certFile == "" {
		certFile = os.Getenv(EnvClientCertFile)
	}
	if keyFile == "" {
		keyFile = os.Getenv(EnvClientKeyFile)
	}
	return certFile, keyFile
}
