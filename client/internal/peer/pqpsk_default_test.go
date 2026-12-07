package peer

import (
	"testing"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// TestPQSessionExplicitOffIsInert asserts that an explicit off leaves the
// post-quantum exchange inert: no session, no advertised key material, no
// behavior change. The zero value means auto like the flag default, so only
// an explicit opt-out disables the exchange.
func TestPQSessionExplicitOffIsInert(t *testing.T) {
	conn := &Conn{config: ConnConfig{PQPSKMode: PQPSKModeOff}}
	if sess := conn.newPQSession(); sess != nil {
		t.Fatalf("explicit off must not start the post-quantum exchange")
	}
}

// TestPQSessionAutoAdvertises pins the opt-in contrast: with auto explicitly
// configured the session exists and produces offer material, so the inert
// default above is a deliberate choice rather than a broken exchange.
func TestPQSessionAutoAdvertises(t *testing.T) {
	local, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	remote, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	conn := &Conn{config: ConnConfig{
		PQPSKMode: PQPSKModeAuto,
		LocalKey:  local.PublicKey().String(),
		Key:       remote.PublicKey().String(),
	}}
	conn.Log = pqTestLog()
	sess := conn.newPQSession()
	if sess == nil {
		t.Fatalf("auto mode must start the post-quantum exchange")
	}
	offer := pqOfferFrom(sess)
	if offer == nil || offer.PQPSK == nil {
		t.Fatalf("auto mode must advertise key material in the offer")
	}
}

// TestPQProtectionMethodInSnapshot verifies the status snapshot reports the
// active protection method per peer: built-in when the exchange holds a
// confirmed key, rosenpass when it manages the key, none otherwise.
func TestPQProtectionMethodInSnapshot(t *testing.T) {
	recorder := NewRecorder("https://mgm")
	recorder.SetPQBuiltinProtectedValidator(func(key string) bool { return key == "builtin-peer" })
	recorder.SetRosenpassProtectedValidator(func(key string) bool { return key == "rosenpass-peer" })

	for _, tc := range []struct {
		pubKey string
		want   string
	}{
		{"builtin-peer", pqProtectionBuiltinMLKEM1024},
		{"rosenpass-peer", pqProtectionRosenpass},
		{"plain-peer", pqProtectionNone},
	} {
		if err := recorder.AddPeer(tc.pubKey, "peer.example.com", "100.64.0.1", ""); err != nil {
			t.Fatal(err)
		}
		if err := recorder.UpdatePeerState(State{PubKey: tc.pubKey}); err != nil {
			t.Fatal(err)
		}
		var got string
		for _, s := range recorder.GetFullStatus().Peers {
			if s.PubKey == tc.pubKey {
				got = s.PQProtection
			}
		}
		if got != tc.want {
			t.Errorf("peer %s: protection %q, want %q", tc.pubKey, got, tc.want)
		}
	}
}
