package internal

import (
	"bytes"
	"testing"

	"github.com/netbirdio/netbird/client/internal/peer"
	"github.com/netbirdio/netbird/client/internal/pqpsk"
	sProto "github.com/netbirdio/netbird/shared/signal/proto"
)

// TestConvertToOfferAnswerPQPSKRoundTrip proves the post-quantum exchange
// material survives the signal wire path: what one side marshals into the
// encrypted body is exactly what the other side reads out of it.
func TestConvertToOfferAnswerPQPSKRoundTrip(t *testing.T) {
	ek := bytes.Repeat([]byte{0x42}, pqpsk.EncapsulationKeySize)
	in := &sProto.Message{
		Body: &sProto.Body{
			Type:    sProto.Body_OFFER,
			Payload: "ufrag:pwd",
			PqPSKConfig: &sProto.PQPSKConfig{
				Version:          pqpsk.Version,
				EncapsulationKey: ek,
			},
		},
	}

	oa, err := convertToOfferAnswer(in)
	if err != nil {
		t.Fatalf("convertToOfferAnswer: %v", err)
	}
	if oa.PQPSK == nil {
		t.Fatal("pq material lost in conversion")
	}
	if oa.PQPSK.Version != pqpsk.Version {
		t.Fatalf("version %d, want %d", oa.PQPSK.Version, pqpsk.Version)
	}
	if !bytes.Equal(oa.PQPSK.EncapsulationKey, ek) {
		t.Fatal("encapsulation key corrupted in conversion")
	}
}

// TestConvertToOfferAnswerWithoutPQPSK proves a peer that never heard of the
// exchange still converts cleanly, which is the old-peer fallback path.
func TestConvertToOfferAnswerWithoutPQPSK(t *testing.T) {
	in := &sProto.Message{
		Body: &sProto.Body{
			Type:    sProto.Body_OFFER,
			Payload: "ufrag:pwd",
		},
	}
	oa, err := convertToOfferAnswer(in)
	if err != nil {
		t.Fatalf("convertToOfferAnswer: %v", err)
	}
	if oa.PQPSK != nil {
		t.Fatal("pq material appeared out of thin air")
	}
}

// TestPQPSKProtoConversionNil covers the nil-safe boundary helpers.
func TestPQPSKProtoConversionNil(t *testing.T) {
	if peer.PQPSKFromProto(nil) != nil {
		t.Fatal("nil proto must convert to nil material")
	}
}
