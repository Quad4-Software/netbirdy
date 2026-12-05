package peer

import (
	"bytes"
	"crypto/rand"
	"testing"

	log "github.com/sirupsen/logrus"
)

func pqTestKeys(t *testing.T) (smaller, larger []byte) {
	t.Helper()
	for {
		a := make([]byte, 32)
		b := make([]byte, 32)
		if _, err := rand.Read(a); err != nil {
			t.Fatal(err)
		}
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		if bytes.Compare(a, b) < 0 {
			return a, b
		}
		if bytes.Compare(a, b) > 0 {
			return b, a
		}
	}
}

func pqTestLog() *log.Entry {
	return log.WithField("test", "pq")
}

// exchangeOffers simulates the wire: alice offers, bob answers, alice
// completes. Returns both sessions.
func pqPair(modeA, modeB PQPSKMode, keyA, keyB []byte) (a, b *pqSession) {
	a = newPQSession(pqTestLog(), modeA, keyA, keyB, nil)
	b = newPQSession(pqTestLog(), modeB, keyB, keyA, nil)
	return a, b
}

func pqOfferFrom(s *pqSession) *OfferAnswer {
	sid := ICESessionID("session-1")
	return &OfferAnswer{PQPSK: s.outgoingOfferMaterial("session-1"), SessionID: &sid}
}

func TestPQSessionRoundTrip(t *testing.T) {
	small, large := pqTestKeys(t)
	alice, bob := pqPair(PQPSKModeAuto, PQPSKModeAuto, small, large)

	offer := pqOfferFrom(alice)
	if offer.PQPSK == nil {
		t.Fatal("offer carries no material in auto mode")
	}
	answerMaterial := bob.onRemoteOffer(offer)
	if answerMaterial == nil {
		t.Fatal("answerer produced no answer material")
	}
	alice.onRemoteAnswer(&OfferAnswer{PQPSK: answerMaterial})

	ka, kb := alice.key(), bob.key()
	if ka == nil || kb == nil {
		t.Fatal("both sides must hold the key after the exchange")
	}
	if !bytes.Equal(ka, kb) {
		t.Fatal("both sides must derive the same key")
	}
}

func TestPQSessionGlareSmallerKeyWins(t *testing.T) {
	small, large := pqTestKeys(t)
	// alice has the smaller key, both offer at once.
	alice, bob := pqPair(PQPSKModeAuto, PQPSKModeAuto, small, large)

	offerA := pqOfferFrom(alice)
	offerB := pqOfferFrom(bob)

	// bob (larger key) loses glare: discards his offer, answers alice's.
	answerB := bob.onRemoteOffer(offerA)
	if answerB == nil {
		t.Fatal("the glare loser must answer the winning offer")
	}
	// alice (smaller key) wins glare: ignores bob's material.
	if mat := alice.onRemoteOffer(offerB); mat != nil {
		t.Fatal("the glare winner must not answer the losing offer")
	}

	alice.onRemoteAnswer(&OfferAnswer{PQPSK: answerB})
	if !bytes.Equal(alice.key(), bob.key()) || alice.key() == nil {
		t.Fatal("glare resolution must converge on one shared key")
	}
}

func TestPQSessionOffModeSilent(t *testing.T) {
	small, large := pqTestKeys(t)
	alice, bob := pqPair(PQPSKModeOff, PQPSKModeAuto, small, large)
	if mat := alice.outgoingOfferMaterial("s"); mat != nil {
		t.Fatal("off mode must not produce offer material")
	}
	if mat := alice.onRemoteOffer(pqOfferFrom(bob)); mat != nil {
		t.Fatal("off mode must not answer")
	}
}

func TestPQSessionRequireGateRefusesIncomplete(t *testing.T) {
	small, large := pqTestKeys(t)
	alice, _ := pqPair(PQPSKModeRequire, PQPSKModeAuto, small, large)
	if _, ok := alice.endpointGate(); ok {
		t.Fatal("require mode must refuse to configure before the exchange completes")
	}
}

func TestPQSessionNoDowngradeAfterAdvertised(t *testing.T) {
	small, large := pqTestKeys(t)
	alice, bob := pqPair(PQPSKModeAuto, PQPSKModeAuto, small, large)

	// bob advertises support in an answer that crosses alice's in flight, so
	// no exchange completes, but the advertisement latches: alice must not
	// fall back to a classical key afterwards.
	_ = bob
	alice.onRemoteAnswer(pqOfferFrom(bob))
	if _, ok := alice.endpointGate(); ok {
		t.Fatal("a peer that advertised support must never be downgraded, even in auto mode")
	}
}

func TestPQSessionAutoFallbackForOldPeer(t *testing.T) {
	small, large := pqTestKeys(t)
	alice, _ := pqPair(PQPSKModeAuto, PQPSKModeAuto, small, large)
	// No material ever received: the gate passes with a nil key, meaning the
	// caller falls through to classical handling.
	key, ok := alice.endpointGate()
	if !ok {
		t.Fatal("auto mode must connect classically to a peer that never advertised")
	}
	if key != nil {
		t.Fatal("no derived key exists before the exchange completes")
	}
}

func TestPQSessionTamperedAnswerProgramsNothing(t *testing.T) {
	small, large := pqTestKeys(t)
	alice, bob := pqPair(PQPSKModeAuto, PQPSKModeAuto, small, large)

	offer := pqOfferFrom(alice)
	answerMaterial := bob.onRemoteOffer(offer)
	answerMaterial.Ciphertext[0] ^= 0xff
	alice.onRemoteAnswer(&OfferAnswer{PQPSK: answerMaterial})
	if alice.key() != nil {
		t.Fatal("a tampered ciphertext must not produce a key")
	}
}

func TestPQSessionRestartRefreshesOffer(t *testing.T) {
	small, large := pqTestKeys(t)
	alice, _ := pqPair(PQPSKModeAuto, PQPSKModeAuto, small, large)
	first := alice.outgoingOfferMaterial("s")
	alice.restart()
	second := alice.outgoingOfferMaterial("s")
	if bytes.Equal(first.EncapsulationKey, second.EncapsulationKey) {
		t.Fatal("a restarted exchange must use fresh key material")
	}
}

func TestPQSessionReplayedOfferKeepsConfirmedKey(t *testing.T) {
	small, large := pqTestKeys(t)
	alice, bob := pqPair(PQPSKModeAuto, PQPSKModeAuto, small, large)

	offer := pqOfferFrom(alice)
	answerMaterial := bob.onRemoteOffer(offer)
	alice.onRemoteAnswer(&OfferAnswer{PQPSK: answerMaterial})
	confirmed := append([]byte(nil), bob.key()...)

	// The same offer retransmitted or replayed after completion must get the
	// original answer back, not a fresh encapsulation the peer never learns.
	replay := bob.onRemoteOffer(offer)
	if replay == nil {
		t.Fatal("a retransmitted offer must still be answered")
	}
	if !bytes.Equal(replay.Ciphertext, answerMaterial.Ciphertext) {
		t.Fatal("a replayed offer must not trigger a fresh encapsulation")
	}
	if !bytes.Equal(bob.key(), confirmed) {
		t.Fatal("the confirmed key must survive a replayed offer")
	}

	// A genuinely restarted peer offers fresh key material and gets a fresh
	// answer, which is the recovery path.
	restarted := newPQSession(pqTestLog(), PQPSKModeAuto, small, large, nil)
	fresh := pqOfferFrom(restarted)
	if fresh.PQPSK == nil {
		t.Fatal("a restarted exchange must offer fresh material")
	}
	if mat := bob.onRemoteOffer(fresh); mat == nil {
		t.Fatal("a restarted peer must get a fresh answer")
	} else if bytes.Equal(mat.Ciphertext, answerMaterial.Ciphertext) {
		t.Fatal("a fresh offer must not reuse the cached answer")
	}

	// Corrupted material is refused rather than answered.
	broken := pqOfferFrom(restarted)
	broken.PQPSK.EncapsulationKey = broken.PQPSK.EncapsulationKey[:100]
	if mat := bob.onRemoteOffer(broken); mat != nil {
		t.Fatal("corrupted key material must be refused")
	}
}
