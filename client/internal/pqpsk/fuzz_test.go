package pqpsk

import (
	"testing"
)

// FuzzValidateOffer feeds hostile version and key material to the validator.
// It must never panic, and anything it accepts must have exact wire sizes.
func FuzzValidateOffer(f *testing.F) {
	offer, err := NewOffer()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(Version, offer.EncapsulationKey())
	f.Add(uint32(0), []byte{})
	f.Add(uint32(1), make([]byte, EncapsulationKeySize+1))
	f.Fuzz(func(t *testing.T, version uint32, ek []byte) {
		err := ValidateOffer(version, ek)
		if err == nil {
			if version != Version {
				t.Fatalf("accepted version %d", version)
			}
			if len(ek) != EncapsulationKeySize {
				t.Fatalf("accepted %d byte key", len(ek))
			}
		}
	})
}

// FuzzValidateAnswer does the same for answers.
func FuzzValidateAnswer(f *testing.F) {
	f.Add(Version, make([]byte, CiphertextSize), make([]byte, BindingSize))
	f.Add(uint32(99), []byte(nil), []byte(nil))
	f.Fuzz(func(t *testing.T, version uint32, ct, binding []byte) {
		err := ValidateAnswer(version, ct, binding)
		if err == nil {
			if version != Version || len(ct) != CiphertextSize || len(binding) != BindingSize {
				t.Fatal("accepted malformed answer")
			}
		}
	})
}

// FuzzAnswerMutatedKey feeds mutated encapsulation keys to Answer. ML-KEM key
// parsing must never panic regardless of input bytes.
func FuzzAnswerMutatedKey(f *testing.F) {
	offer, err := NewOffer()
	if err != nil {
		f.Fatal(err)
	}
	valid := offer.EncapsulationKey()
	f.Add(valid, byte(1), uint16(0))
	f.Add(valid, byte(0xff), uint16(1567))
	f.Fuzz(func(t *testing.T, base []byte, mask byte, off uint16) {
		mutated := append([]byte(nil), base...)
		if len(mutated) > 0 {
			mutated[int(off)%len(mutated)] ^= mask
		}
		_, _, _, _ = Answer(mutated, testInput())
	})
}
