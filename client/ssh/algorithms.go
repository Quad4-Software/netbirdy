//go:build !js

package ssh

import gossh "golang.org/x/crypto/ssh"

// SecureKeyExchanges is the embedded SSH key-exchange preference order.
var SecureKeyExchanges = []string{
	gossh.KeyExchangeMLKEM768X25519,
	gossh.KeyExchangeCurve25519,
	gossh.KeyExchangeECDHP384,
	gossh.KeyExchangeECDHP521,
}

// SecureCiphers is the embedded SSH cipher preference order. CBC and arcfour
// constructions are intentionally absent.
var SecureCiphers = []string{
	gossh.CipherChaCha20Poly1305,
	gossh.CipherAES256GCM,
	gossh.CipherAES128GCM,
	gossh.CipherAES256CTR,
	gossh.CipherAES128CTR,
}

// SecureMACs is the embedded SSH MAC preference order. SHA-1 MACs are absent.
var SecureMACs = []string{
	gossh.HMACSHA512ETM,
	gossh.HMACSHA256ETM,
	gossh.HMACSHA512,
	gossh.HMACSHA256,
}

// SecureHostKeyAlgorithms is the host and user public-key algorithm order.
// ssh-rsa is absent because it signs with SHA-1.
var SecureHostKeyAlgorithms = []string{
	gossh.KeyAlgoED25519,
	gossh.KeyAlgoECDSA256,
	gossh.KeyAlgoECDSA384,
	gossh.KeyAlgoECDSA521,
	gossh.KeyAlgoRSASHA512,
	gossh.KeyAlgoRSASHA256,
}

// ApplySecureConfig applies the embedded SSH algorithm policy.
func ApplySecureConfig(config *gossh.Config) {
	config.KeyExchanges = append([]string(nil), SecureKeyExchanges...)
	config.Ciphers = append([]string(nil), SecureCiphers...)
	config.MACs = append([]string(nil), SecureMACs...)
}

// ApplySecureClientConfig applies the embedded SSH algorithm policy to a client.
func ApplySecureClientConfig(config *gossh.ClientConfig) {
	ApplySecureConfig(&config.Config)
	config.HostKeyAlgorithms = append([]string(nil), SecureHostKeyAlgorithms...)
}

// ApplySecureServerConfig applies the embedded SSH algorithm policy to a server.
func ApplySecureServerConfig(config *gossh.ServerConfig) {
	ApplySecureConfig(&config.Config)
	config.PublicKeyAuthAlgorithms = append([]string(nil), SecureHostKeyAlgorithms...)
}
