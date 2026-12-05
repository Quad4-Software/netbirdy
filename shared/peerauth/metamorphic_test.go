package peerauth

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	wgtypes "golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

func issueTestToken(t *testing.T, priv ed25519.PrivateKey, wgPub wgtypes.Key, authPub ed25519.PublicKey, expiry time.Time) []byte {
	t.Helper()
	tok, err := IssueEd25519Token(priv, Token{
		Algo:    AlgoEd25519,
		KeyID:   Ed25519KeyID(priv.Public().(ed25519.PublicKey)),
		Expiry:  expiry,
		WGPub:   wgPub,
		AuthPub: authPub,
	})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// TestHostnameCaseAndDotEquivalence is metamorphic: case and trailing dot
// variations of one name must normalize to the same string.
func TestHostnameCaseAndDotEquivalence(t *testing.T) {
	base, err := NormalizeHostname("relay.example.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{
		"RELAY.EXAMPLE.COM", "Relay.Example.Com", "relay.example.com.",
		"RELAY.EXAMPLE.COM.", " relay.example.com ",
	} {
		got, err := NormalizeHostname(variant)
		if err != nil {
			t.Fatalf("%q: %v", variant, err)
		}
		if got != base {
			t.Fatalf("%q normalized to %q, want %q", variant, got, base)
		}
	}
}

// TestIPv6SpellingsCollapse is metamorphic: every spelling of one IPv6
// address is the same proof hostname.
func TestIPv6SpellingsCollapse(t *testing.T) {
	base, err := NormalizeHostname("::1")
	if err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"0:0:0:0:0:0:0:1", "0000::0001", "0::0.0.0.1"} {
		got, err := NormalizeHostname(variant)
		if err != nil {
			t.Fatalf("%q: %v", variant, err)
		}
		if got != base {
			t.Fatalf("%q normalized to %q, want %q", variant, got, base)
		}
	}
}

// TestTokenRoundTrip is metamorphic: a token's payload survives the wire
// encoding unchanged.
func TestTokenRoundTrip(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	wg, _ := wgtypes.GeneratePrivateKey()
	expiry := time.Now().Add(time.Hour).Truncate(time.Second)
	raw := issueTestToken(t, priv, wg.PublicKey(), pub, expiry)
	parsed, err := ParseTokenPayload(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(parsed.AuthPub, pub) {
		t.Fatal("auth key changed in round trip")
	}
	if parsed.WGPub != wg.PublicKey() {
		t.Fatal("wireguard key changed in round trip")
	}
	if !parsed.Expiry.Equal(expiry) {
		t.Fatalf("expiry %v, want %v", parsed.Expiry, expiry)
	}
}

// TestProofNotReusableAcrossServices is adversarial: a proof signed for the
// relay must not verify for the signal, and the reverse.
func TestProofNotReusableAcrossServices(t *testing.T) {
	authPub, authPriv, _ := ed25519.GenerateKey(rand.Reader)
	wg, _ := wgtypes.GeneratePrivateKey()
	mgmtPub, mgmtPriv, _ := ed25519.GenerateKey(rand.Reader)
	token := issueTestToken(t, mgmtPriv, wg.PublicKey(), authPub, time.Now().Add(time.Hour))
	keys, err := NewEd25519Keys([]ed25519.PublicKey{mgmtPub})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	host := "relay.example.com"

	relayProof, err := SignProof(authPriv, ServiceRelay, token, host, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyProof(authPub, ServiceSignal, token, relayProof, []string{host}, now, 0); err == nil {
		t.Fatal("relay proof accepted for the signal service")
	}
	signalProof, err := SignProof(authPriv, ServiceSignal, token, host, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyProof(authPub, ServiceRelay, token, signalProof, []string{host}, now, 0); err == nil {
		t.Fatal("signal proof accepted for the relay service")
	}
	if err := VerifyProof(authPub, ServiceRelay, token, relayProof, []string{host}, now, 0); err != nil {
		t.Fatalf("correct proof refused: %v", err)
	}
	_ = keys
}

// TestProofNotReusableAcrossHostnames is adversarial: a proof for one
// hostname must not verify for another, including case and unicode tricks.
func TestProofNotReusableAcrossHostnames(t *testing.T) {
	authPub, authPriv, _ := ed25519.GenerateKey(rand.Reader)
	wg, _ := wgtypes.GeneratePrivateKey()
	_, mgmtPriv, _ := ed25519.GenerateKey(rand.Reader)
	token := issueTestToken(t, mgmtPriv, wg.PublicKey(), authPub, time.Now().Add(time.Hour))
	now := time.Now()

	proof, err := SignProof(authPriv, ServiceRelay, token, "relay-a.example.com", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, evil := range []string{"relay-b.example.com", "relay-a.example.com.evil.com", "xn--relay-a-xyz.example.com"} {
		if err := VerifyProof(authPub, ServiceRelay, token, proof, []string{evil}, now, 0); err == nil {
			t.Fatalf("proof for relay-a accepted against %q", evil)
		}
	}
	// The configured name in a different case or with a trailing dot is the
	// same host, not a different one.
	if err := VerifyProof(authPub, ServiceRelay, token, proof, []string{"RELAY-A.EXAMPLE.COM."}, now, 0); err != nil {
		t.Fatalf("case/dot variant of the same host refused: %v", err)
	}
}

// TestProofKeySwapRefused is adversarial: a proof signed by one auth key must
// not verify against the token of a peer with a different key.
func TestProofKeySwapRefused(t *testing.T) {
	authPub, authPriv, _ := ed25519.GenerateKey(rand.Reader)
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	wg, _ := wgtypes.GeneratePrivateKey()
	_, mgmtPriv, _ := ed25519.GenerateKey(rand.Reader)
	token := issueTestToken(t, mgmtPriv, wg.PublicKey(), authPub, time.Now().Add(time.Hour))
	now := time.Now()
	host := "relay.example.com"

	proof, err := SignProof(authPriv, ServiceRelay, token, host, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyProof(otherPub, ServiceRelay, token, proof, []string{host}, now, 0); err == nil {
		t.Fatal("proof accepted against a different auth key")
	}
}

// TestOldProofRejectedWithTimeCheck is adversarial: with clock checking on, a
// proof signed long ago must be refused.
func TestOldProofRejectedWithTimeCheck(t *testing.T) {
	authPub, authPriv, _ := ed25519.GenerateKey(rand.Reader)
	wg, _ := wgtypes.GeneratePrivateKey()
	_, mgmtPriv, _ := ed25519.GenerateKey(rand.Reader)
	token := issueTestToken(t, mgmtPriv, wg.PublicKey(), authPub, time.Now().Add(time.Hour))
	now := time.Now()
	host := "relay.example.com"

	stale, err := SignProof(authPriv, ServiceRelay, token, host, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyProof(authPub, ServiceRelay, token, stale, []string{host}, now, DefaultSkew); err == nil {
		t.Fatal("hour-old proof accepted with time checking on")
	}
}
