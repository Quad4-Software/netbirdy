package messages

import (
	"bytes"
	"math/rand"
	"testing"
)

// TestPeerStateBatchingPreservesOrder is metamorphic: whatever the batch
// size, marshaling then unmarshaling peer state messages must yield the
// exact peer sequence in the original order, and the concatenation across
// batches must be identical for every batch size.
func TestPeerStateBatchingPreservesOrder(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	ids := make([]PeerID, 250)
	for i := range ids {
		_, _ = rng.Read(ids[i][:])
	}

	decodeAll := func(t *testing.T, msgs [][]byte) []PeerID {
		t.Helper()
		var out []PeerID
		for _, msg := range msgs {
			got, err := UnmarshalPeersOnlineMsg(msg)
			if err != nil {
				t.Fatalf("batch does not decode: %v", err)
			}
			out = append(out, got...)
		}
		return out
	}

	full, err := MarshalPeersOnline(ids, MaxMessageSize)
	if err != nil {
		t.Fatal(err)
	}
	reference := decodeAll(t, full)
	if len(reference) != len(ids) {
		t.Fatalf("unbatched round trip lost peers: %d of %d", len(reference), len(ids))
	}
	for i := range ids {
		if !bytes.Equal(reference[i][:], ids[i][:]) {
			t.Fatalf("peer %d reordered in unbatched round trip", i)
		}
	}

	for _, maxMsgSize := range []int{64, 100, 256, 512, 1500, 9000} {
		msgs, err := MarshalPeersOnline(ids, maxMsgSize)
		if err != nil {
			t.Fatalf("maxMsgSize %d: %v", maxMsgSize, err)
		}
		got := decodeAll(t, msgs)
		if len(got) != len(ids) {
			t.Fatalf("maxMsgSize %d: got %d peers, want %d", maxMsgSize, len(got), len(ids))
		}
		for i := range ids {
			if !bytes.Equal(got[i][:], ids[i][:]) {
				t.Fatalf("maxMsgSize %d: peer %d reordered across batches", maxMsgSize, i)
			}
		}
	}
}

// TestPeerIDPermutationRoundTrip is metamorphic: permuting the input order
// permutes the output the same way; batching neither sorts nor dedupes.
func TestPeerIDPermutationRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	base := make([]PeerID, 40)
	for i := range base {
		_, _ = rng.Read(base[i][:])
	}
	permuted := make([]PeerID, len(base))
	copy(permuted, base)
	rng.Shuffle(len(permuted), func(i, j int) { permuted[i], permuted[j] = permuted[j], permuted[i] })

	msgs, err := MarshalPeersOnline(permuted, 1500)
	if err != nil {
		t.Fatal(err)
	}
	var got []PeerID
	for _, msg := range msgs {
		ids, err := UnmarshalPeersOnlineMsg(msg)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, ids...)
	}
	if len(got) != len(permuted) {
		t.Fatalf("got %d ids, want %d", len(got), len(permuted))
	}
	for i := range permuted {
		if got[i] != permuted[i] {
			t.Fatalf("position %d: input permutation not preserved", i)
		}
	}
}
