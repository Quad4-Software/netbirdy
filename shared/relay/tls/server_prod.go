//go:build !devcert

package tls

import (
	"crypto/tls"
	"fmt"
)

func ServerQUICTLSConfig(originTLSCfg *tls.Config) (*tls.Config, error) {
	if originTLSCfg == nil {
		return nil, fmt.Errorf("valid TLS config is required for QUIC listener")
	}
	cfg := originTLSCfg.Clone()
	cfg.NextProtos = []string{NBalpn}
	// A GetConfigForClient callback, such as the client certificate watcher,
	// returns a clone of the origin config without the QUIC ALPN. Wrap it so
	// every derived config keeps the QUIC protocol list.
	if inner := cfg.GetConfigForClient; inner != nil {
		cfg.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			derived, err := inner(hello)
			if derived != nil {
				derived.NextProtos = []string{NBalpn}
			}
			return derived, err
		}
	}
	return cfg, nil
}
