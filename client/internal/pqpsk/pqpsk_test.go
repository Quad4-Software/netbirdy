package pqpsk

import (
	"bytes"
	"testing"
)

func testInput() TranscriptInput {
	return TranscriptInput{
		SessionID:    "session-1",
		LocalWG:      bytes.Repeat([]byte{1}, 32),
		RemoteWG:     bytes.Repeat([]byte{2}, 32),
		ClassicalPSK: nil,
	}
}

func TestRoundTrip(t *testing.T) {
	in := testInput()
	offer, err := NewOffer()
	if err != nil {
		t.Fatal(err)
	}
	ek := offer.EncapsulationKey()
	if err := ValidateOffer(Version, ek); err != nil {
		t.Fatal(err)
	}
	ct, binding, answerPSK, err := Answer(ek, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateAnswer(Version, ct, binding); err != nil {
		t.Fatal(err)
	}
	offerPSK, err := offer.Complete(ct, binding, in)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(offerPSK, answerPSK) {
		t.Fatal("both sides derived different keys")
	}
	if len(offerPSK) != 32 {
		t.Fatalf("psk size %d", len(offerPSK))
	}
}

func TestSaltIsOrderIndependent(t *testing.T) {
	a := testInput()
	b := testInput()
	b.LocalWG, b.RemoteWG = a.RemoteWG, a.LocalWG

	offerA, _ := NewOffer()
	ek := offerA.EncapsulationKey()
	ct, binding, pskB, err := Answer(ek, b)
	if err != nil {
		t.Fatal(err)
	}
	pskA, err := offerA.Complete(ct, binding, a)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pskA, pskB) {
		t.Fatal("key derivation depends on which side is local")
	}
}

func TestTamperedCiphertextDetected(t *testing.T) {
	in := testInput()
	offer, _ := NewOffer()
	ek := offer.EncapsulationKey()
	ct, binding, _, err := Answer(ek, in)
	if err != nil {
		t.Fatal(err)
	}
	ct[0] ^= 0xff
	if _, err := offer.Complete(ct, binding, in); err == nil {
		t.Fatal("tampered ciphertext not detected")
	}
}

func TestReplayedBindingOnOtherSessionDetected(t *testing.T) {
	in := testInput()
	offer, _ := NewOffer()
	ek := offer.EncapsulationKey()
	ct, binding, _, err := Answer(ek, in)
	if err != nil {
		t.Fatal(err)
	}
	// attacker replays the pair against a different connection attempt
	other := testInput()
	other.SessionID = "session-2"
	if _, err := offer.Complete(ct, binding, other); err == nil {
		t.Fatal("replay on another session not detected")
	}
}

func TestWrongVersionRejected(t *testing.T) {
	if err := ValidateOffer(2, make([]byte, EncapsulationKeySize)); err == nil {
		t.Fatal("offer version 2 accepted")
	}
	if err := ValidateAnswer(0, make([]byte, CiphertextSize), make([]byte, BindingSize)); err == nil {
		t.Fatal("answer version 0 accepted")
	}
	if err := ValidateOffer(Version, make([]byte, EncapsulationKeySize)); err != nil {
		t.Fatal("correct version rejected")
	}
}

func TestWrongSizesRejected(t *testing.T) {
	if err := ValidateOffer(Version, make([]byte, EncapsulationKeySize-1)); err == nil {
		t.Fatal("truncated encapsulation key accepted")
	}
	if err := ValidateOffer(Version, make([]byte, EncapsulationKeySize+64)); err == nil {
		t.Fatal("oversized encapsulation key accepted")
	}
	if err := ValidateAnswer(Version, make([]byte, CiphertextSize-1), make([]byte, BindingSize)); err == nil {
		t.Fatal("truncated ciphertext accepted")
	}
	if err := ValidateAnswer(Version, make([]byte, CiphertextSize), make([]byte, BindingSize-1)); err == nil {
		t.Fatal("truncated binding accepted")
	}
	if _, _, _, err := Answer(make([]byte, 100), testInput()); err == nil {
		t.Fatal("short key answered")
	}
}

func TestGlareTieBreak(t *testing.T) {
	small := bytes.Repeat([]byte{1}, 32)
	large := bytes.Repeat([]byte{2}, 32)
	if !WinsGlare(small, large) {
		t.Fatal("smaller key should win")
	}
	if WinsGlare(large, small) {
		t.Fatal("larger key should lose")
	}
	// both sides agree: the winner is the same regardless of point of view
	if WinsGlare(small, large) == WinsGlare(large, small) {
		t.Fatal("tie break is not deterministic across points of view")
	}
}

func TestOfferCompletesOnce(t *testing.T) {
	in := testInput()
	offer, _ := NewOffer()
	ek := offer.EncapsulationKey()
	ct, binding, _, err := Answer(ek, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := offer.Complete(ct, binding, in); err != nil {
		t.Fatal(err)
	}
	if _, err := offer.Complete(ct, binding, in); err == nil {
		t.Fatal("offer completed twice")
	}
}

func TestDiscardBlocksCompletion(t *testing.T) {
	in := testInput()
	offer, _ := NewOffer()
	ek := offer.EncapsulationKey()
	ct, binding, _, _ := Answer(ek, in)
	offer.Discard()
	if _, err := offer.Complete(ct, binding, in); err == nil {
		t.Fatal("discarded offer completed")
	}
}

func TestClassicalPSKChangesResult(t *testing.T) {
	in := testInput()
	in.ClassicalPSK = bytes.Repeat([]byte{9}, 32)
	offer, _ := NewOffer()
	ek := offer.EncapsulationKey()
	ct, binding, psk1, err := Answer(ek, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := offer.Complete(ct, binding, in); err != nil {
		t.Fatal(err)
	}

	in2 := testInput()
	offer2, _ := NewOffer()
	ek2 := offer2.EncapsulationKey()
	_, _, psk2, err := Answer(ek2, in2)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(psk1, psk2) {
		t.Fatal("configured classical psk does not influence the result")
	}
}

func BenchmarkExchange(b *testing.B) {
	in := testInput()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		offer, err := NewOffer()
		if err != nil {
			b.Fatal(err)
		}
		ct, binding, _, err := Answer(offer.EncapsulationKey(), in)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := offer.Complete(ct, binding, in); err != nil {
			b.Fatal(err)
		}
	}
}
