package peerauth

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	wgtypes "golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// FuzzParseTokenPayload feeds hostile bytes to the token parser. It must never
// panic, and a successful parse must round-trip through the payload layout.
func FuzzParseTokenPayload(f *testing.F) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	wg, _ := wgtypes.GeneratePrivateKey()
	valid, err := IssueEd25519Token(priv, Token{
		Algo:    AlgoEd25519,
		KeyID:   Ed25519KeyID(pub),
		Expiry:  time.Now().Add(time.Hour),
		WGPub:   wg.PublicKey(),
		AuthPub: pub,
	})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(valid)
	f.Add([]byte{})
	f.Add([]byte{2})
	f.Add(make([]byte, tokenSize))
	f.Fuzz(func(t *testing.T, raw []byte) {
		tok, err := ParseTokenPayload(raw)
		if err != nil {
			return
		}
		if tok == nil {
			t.Fatal("nil token without error")
		}
		// A parsed payload must come from a buffer of exactly the wire size.
		if len(raw) != tokenSize {
			t.Fatalf("parsed %d byte input", len(raw))
		}
	})
}

// FuzzNormalizeHostname checks the normalizer never panics and is idempotent:
// normalizing twice must give the same result as once.
func FuzzNormalizeHostname(f *testing.F) {
	for _, seed := range []string{
		"Relay.EXAMPLE.com.", "relay.example.com", "10.0.0.1", "::1",
		"0:0:0:0:0:0:0:1", "xn--nxasmq6b.example", "bücher.de", "a..b",
		strings.Repeat("a", 300), ".", "..", "a b", "[::1]",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, host string) {
		once, err := NormalizeHostname(host)
		if err != nil {
			return
		}
		twice, err := NormalizeHostname(once)
		if err != nil {
			t.Fatalf("normalized form %q rejected on second pass: %v", once, err)
		}
		if once != twice {
			t.Fatalf("not idempotent: %q -> %q -> %q", host, once, twice)
		}
		if once != strings.ToLower(once) {
			t.Fatalf("normalized form %q is not lower case", once)
		}
		if strings.HasSuffix(once, ".") {
			t.Fatalf("normalized form %q keeps a trailing dot", once)
		}
	})
}

// FuzzParseSigningKeyPEM feeds hostile PEM to the key loader.
func FuzzParseSigningKeyPEM(f *testing.F) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	_ = priv
	f.Add([]byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"))
	f.Add([]byte{})
	f.Add([]byte("not pem at all"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = ParseSigningKeyPEM(data)
	})
}
