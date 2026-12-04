// Package tlspolicy builds the TLS baseline shared by NetBirdy services.
package tlspolicy

import (
	"crypto/tls"
	"fmt"
)

// Profile names a key-exchange policy.
type Profile string

const (
	// ProfileModern prefers hybrid post-quantum key exchange while keeping
	// widely available classical fallbacks.
	ProfileModern Profile = "modern"
	// ProfileStrict permits only the CNSA 2.0 aligned hybrid group.
	ProfileStrict Profile = "strict"
)

// ParseMinVersion parses the user-facing TLS version values 1.2 and 1.3.
func ParseMinVersion(value string) (uint16, error) {
	switch value {
	case "1.2":
		return tls.VersionTLS12, nil
	case "1.3":
		return tls.VersionTLS13, nil
	default:
		return 0, fmt.Errorf("invalid minimum TLS version %q: must be 1.2 or 1.3", value)
	}
}

// ParseProfile parses a user-facing TLS profile name.
func ParseProfile(value string) (Profile, error) {
	switch Profile(value) {
	case "", ProfileModern:
		return ProfileModern, nil
	case ProfileStrict:
		return ProfileStrict, nil
	default:
		return "", fmt.Errorf("invalid TLS profile %q: must be modern or strict", value)
	}
}

// Validate reports whether a profile and minimum version can be combined.
func Validate(profile Profile, minVersion uint16) error {
	switch minVersion {
	case tls.VersionTLS12, tls.VersionTLS13:
	default:
		return fmt.Errorf("unsupported minimum TLS version %#x", minVersion)
	}
	if profile == ProfileStrict && minVersion != tls.VersionTLS13 {
		return fmt.Errorf("strict TLS profile requires TLS 1.3")
	}
	return nil
}

// ApplyServer applies the server policy to cfg.
func ApplyServer(cfg *tls.Config, minVersion uint16, profile Profile) error {
	if minVersion == 0 {
		minVersion = tls.VersionTLS13
	}
	if profile == "" {
		profile = ProfileModern
	}
	if err := Validate(profile, minVersion); err != nil {
		return err
	}

	cfg.MinVersion = minVersion
	cfg.CurvePreferences = serverCurves(profile)
	cfg.CipherSuites = nil
	if minVersion == tls.VersionTLS12 {
		cfg.CipherSuites = TLS12CipherSuites()
	}
	return nil
}

// ServerConfig returns a baseline server configuration.
func ServerConfig(minVersion uint16, profile Profile) (*tls.Config, error) {
	cfg := &tls.Config{}
	if err := ApplyServer(cfg, minVersion, profile); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ApplyClient applies the modern key-exchange preference order without
// changing the client's protocol-version defaults.
func ApplyClient(cfg *tls.Config) {
	cfg.CurvePreferences = serverCurves(ProfileModern)
}

func serverCurves(profile Profile) []tls.CurveID {
	if profile == ProfileStrict {
		return []tls.CurveID{tls.SecP384r1MLKEM1024}
	}
	return []tls.CurveID{
		tls.X25519MLKEM768,
		tls.SecP384r1MLKEM1024,
		tls.X25519,
		tls.CurveP384,
	}
}

// TLS12CipherSuites returns the ECDHE AEAD suites allowed for TLS 1.2 opt-in.
func TLS12CipherSuites() []uint16 {
	return []uint16{
		tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
		tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
	}
}
