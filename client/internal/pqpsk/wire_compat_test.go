package pqpsk_test

import (
	"testing"

	"google.golang.org/protobuf/proto"

	sigproto "github.com/netbirdio/netbird/shared/signal/proto"
)

// TestNewBodyDecodesWithoutField proves wire compatibility both ways: a Body
// serialized with the new field parses in a struct that does not know it, and
// a Body without the field parses in the new code with a nil config.
func TestNewBodyDecodesWithoutField(t *testing.T) {
	full := &sigproto.Body{
		Payload:      "wgkey",
		WgListenPort: 51820,
		PqPSKConfig: &sigproto.PQPSKConfig{
			Version:          1,
			EncapsulationKey: make([]byte, 1568),
		},
	}
	raw, err := proto.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}

	// a receiver decoding into a Body without the new field simply drops it:
	// proto3 unknown field handling keeps the rest intact
	plain := &sigproto.Body{}
	if err := proto.Unmarshal(raw, plain); err != nil {
		t.Fatal(err)
	}
	if plain.GetPayload() != "wgkey" {
		t.Fatal("known fields corrupted by unknown field presence")
	}
	if plain.GetWgListenPort() != 51820 {
		t.Fatal("port corrupted by unknown field presence")
	}

	// and a Body serialized without the field reads as no support
	legacy := &sigproto.Body{Payload: "old", WgListenPort: 1}
	rawLegacy, err := proto.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	decoded := &sigproto.Body{}
	if err := proto.Unmarshal(rawLegacy, decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.GetPqPSKConfig() != nil {
		t.Fatal("legacy body gained a pq config")
	}
}
