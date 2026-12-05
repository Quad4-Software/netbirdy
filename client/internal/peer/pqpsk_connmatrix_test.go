package peer

import (
	"net/netip"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/netbirdio/netbird/client/internal/peer/guard"
)

func pqMatrixConn(t *testing.T, mode PQPSKMode) *Conn {
	t.Helper()
	conf := connConf
	conf.PQPSKMode = mode
	conf.Timeout = time.Second
	conf.WgConfig.AllowedIps = []netip.Prefix{netip.MustParsePrefix("100.64.0.2/32")}
	sd := ServiceDependencies{
		StatusRecorder:     NewRecorder("https://mgm"),
		SrWatcher:          guard.NewSRWatcher(nil, nil, nil, conf.ICEConfig),
		PeerConnDispatcher: testDispatcher,
	}
	conn, err := NewConn(conf, sd)
	if err != nil {
		t.Fatal(err)
	}
	// the session is normally created in open(); the gate logic under test
	// lives below the transport machinery, so wire it directly
	conn.pq = conn.newPQSession()
	t.Cleanup(func() { conn.Close(false) })
	return conn
}

// pqMatrixOffer builds a remote offer carrying valid key material from a
// fresh peer, as a supporting client would send it.
func pqMatrixOffer(t *testing.T, conn *Conn) *OfferAnswer {
	t.Helper()
	remote := newPQSession(pqTestLog(), PQPSKModeAuto, mustParseWGKey(t, connConf.Key), mustParseWGKey(t, connConf.LocalKey), nil)
	return pqOfferFrom(remote)
}

func mustParseWGKey(t *testing.T, s string) []byte {
	t.Helper()
	k, err := wgtypes.ParseKey(s)
	if err != nil {
		t.Fatal(err)
	}
	return k[:]
}

// TestConnMatrixAutoVsOldPeer models a peer running an old client: its
// messages never carry PQPSK material because its proto cannot decode the
// field. Auto mode must connect classically without stranding.
func TestConnMatrixAutoVsOldPeer(t *testing.T) {
	conn := pqMatrixConn(t, PQPSKModeAuto)
	conn.pq.onRemoteOffer(&OfferAnswer{IceCredentials: IceCredentials{UFrag: "u", Pwd: "p"}})
	key, ok := conn.endpointPresharedKey(nil)
	if !ok {
		t.Fatalf("auto mode must connect classically against a peer that never advertised support")
	}
	if key != nil {
		t.Fatalf("no post-quantum key may be programmed against a peer that never advertised support")
	}
}

// TestConnMatrixRequireVsOldPeer refuses the peer instead.
func TestConnMatrixRequireVsOldPeer(t *testing.T) {
	conn := pqMatrixConn(t, PQPSKModeRequire)
	conn.pq.onRemoteOffer(&OfferAnswer{IceCredentials: IceCredentials{UFrag: "u", Pwd: "p"}})
	if _, ok := conn.endpointPresharedKey(nil); ok {
		t.Fatalf("require mode must refuse a peer that cannot complete the exchange")
	}
}

// TestConnMatrixOffIsInert never runs the exchange even when the remote
// supports it.
func TestConnMatrixOffIsInert(t *testing.T) {
	conn := pqMatrixConn(t, PQPSKModeOff)
	if conn.pq != nil {
		t.Fatalf("off mode must not create the exchange session")
	}
	key, ok := conn.endpointPresharedKey(nil)
	if !ok {
		t.Fatalf("off mode must connect classically")
	}
	if key != nil {
		t.Fatalf("off mode must never program a post-quantum key")
	}
}

// TestConnMatrixNoDowngradeAfterAdvertised pins the strip-resistance rule:
// once the peer advertised support, the endpoint is not configured at all
// while the exchange is incomplete, even in auto mode. The offerer side is
// the interesting case: the peer advertised, the answer has not confirmed,
// and a classical fallback now would be the downgrade.
func TestConnMatrixNoDowngradeAfterAdvertised(t *testing.T) {
	conn := pqMatrixConn(t, PQPSKModeAuto)

	// the peer advertises support inside an answer whose material is then
	// truncated: the advertisement is real, the confirmation fails, and the
	// exchange stays incomplete
	answer := pqMatrixAnswer(t, conn)
	answer.PQPSK.Ciphertext = answer.PQPSK.Ciphertext[:8]
	conn.pq.onRemoteAnswer(answer)

	if conn.pq.key() != nil {
		t.Fatalf("a tampered answer must never complete the exchange")
	}
	conn.pq.mu.Lock()
	advertised := conn.pq.remoteAdvertised
	conn.pq.mu.Unlock()
	if !advertised {
		t.Fatalf("the truncated answer still advertised support")
	}
	if _, ok := conn.endpointPresharedKey(nil); ok {
		t.Fatalf("the endpoint must not be configured while the exchange is incomplete")
	}
}

// pqMatrixAnswer builds an answer carrying valid material from a supporting
// peer that completed its side of the exchange.
func pqMatrixAnswer(t *testing.T, conn *Conn) *OfferAnswer {
	t.Helper()
	remote := newPQSession(pqTestLog(), PQPSKModeAuto, mustParseWGKey(t, connConf.Key), mustParseWGKey(t, connConf.LocalKey), nil)
	offer := pqOfferFrom(remote)
	// the local side must be offering for the answer to be meaningful
	if conn.pq.outgoingOfferMaterial("session-test") == nil {
		t.Fatalf("the local side must produce offer material")
	}
	answerer := newPQSession(pqTestLog(), PQPSKModeAuto, mustParseWGKey(t, connConf.Key), mustParseWGKey(t, connConf.LocalKey), nil)
	mat := answerer.onRemoteOffer(offer)
	if mat == nil {
		t.Fatalf("the answerer must produce answer material")
	}
	return &OfferAnswer{PQPSK: mat}
}
