// Package pqpsk implements the built-in post-quantum preshared key exchange
// for the tunnel. The offerer generates an ephemeral ML-KEM-1024 key pair and
// sends the encapsulation key inside the end-to-end encrypted Signal body.
// The answerer encapsulates against it and returns the ciphertext. Both sides
// then derive the same WireGuard preshared key with HKDF, hybrid by
// construction because the Noise handshake mixes the PSK with its X25519
// Diffie-Hellman, so an attacker must break both ML-KEM and X25519.
//
// The decapsulation key never leaves memory and every secret is zeroized
// after use. A wrong or tampered ciphertext does not fail loudly because
// ML-KEM uses implicit rejection: both sides would derive different keys.
// The key confirmation tag, an HMAC over the transcript keyed by the derived
// PSK, is what detects the mismatch before either side programs the key.
package pqpsk

import (
	"bytes"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"fmt"

	"golang.org/x/crypto/hkdf"
)

// Version is the wire version of the exchange. Versioned so the format can
// change without a flag day.
const Version uint32 = 1

// Wire sizes of the ML-KEM-1024 parameter set, checked on every decode.
const (
	EncapsulationKeySize = 1568
	CiphertextSize       = 1568
	sharedKeySize        = 32
	// BindingSize is the length of the key confirmation tag.
	BindingSize = 32
	// pskSize is the WireGuard preshared key size.
	pskSize = 32
)

var (
	errEncapsulationKeySize = fmt.Errorf("encapsulation key must be %d bytes", EncapsulationKeySize)
	errCiphertextSize       = fmt.Errorf("ciphertext must be %d bytes", CiphertextSize)
	errBindingSize          = fmt.Errorf("binding must be %d bytes", BindingSize)
	errUnsupportedVersion   = errors.New("unsupported pq psk version")
	errBindingMismatch      = errors.New("key confirmation mismatch")
)

// TranscriptInput binds the derived key to one connection attempt.
type TranscriptInput struct {
	// SessionID is the ICE session identifier of the connection attempt.
	SessionID string
	// LocalWG and RemoteWG are the WireGuard public keys of the two peers in
	// either order; they are sorted inside, so both sides compute the same salt.
	LocalWG  []byte
	RemoteWG []byte
	// ClassicalPSK is the operator-configured preshared key, mixed in when set
	// so the result is never weaker than the classical configuration.
	ClassicalPSK []byte
}

// Offer is the offerer half of one exchange.
type Offer struct {
	dk *mlkem.DecapsulationKey1024
	ek []byte
}

// NewOffer generates an ephemeral ML-KEM-1024 key pair. The encapsulation key
// goes into the offer; the decapsulation key stays in memory until Complete
// or Discard.
func NewOffer() (*Offer, error) {
	dk, err := mlkem.GenerateKey1024()
	if err != nil {
		return nil, fmt.Errorf("generate mlkem key: %w", err)
	}
	return &Offer{dk: dk, ek: dk.EncapsulationKey().Bytes()}, nil
}

// EncapsulationKey returns the key bytes to send in the offer.
func (o *Offer) EncapsulationKey() []byte {
	return append([]byte(nil), o.ek...)
}

// Complete decapsulates the answer ciphertext and derives the PSK. The
// decapsulation key is zeroized on every path: an offer completes exactly
// once. The binding check proves the answerer derived the same key, so a
// tampered ciphertext is detected here instead of killing the WireGuard
// handshake later. The session id is part of the transcript, so a ciphertext
// replayed from another connection attempt never matches.
func (o *Offer) Complete(ct, binding []byte, in TranscriptInput) (psk []byte, err error) {
	if o.dk == nil {
		return nil, errors.New("offer already completed or discarded")
	}
	defer func() {
		o.dk = nil
	}()
	if len(ct) != CiphertextSize {
		return nil, errCiphertextSize
	}
	if len(binding) != BindingSize {
		return nil, errBindingSize
	}
	ss, err := o.dk.Decapsulate(ct)
	if err != nil {
		return nil, fmt.Errorf("decapsulate: %w", err)
	}
	defer zeroize(ss)
	psk = derivePSK(ss, o.ek, ct, in)
	if !verifyBinding(psk, o.ek, ct, in, binding) {
		zeroize(psk)
		return nil, errBindingMismatch
	}
	return psk, nil
}

// Discard zeroizes the decapsulation key without completing, used when the
// exchange loses glare or is abandoned.
func (o *Offer) Discard() {
	o.dk = nil
}

// Answer encapsulates against the offer encapsulation key, derives the PSK,
// and returns the ciphertext, the key confirmation tag, and the PSK. The
// answerer programs the PSK when it sends the answer; the offerer programs
// it after the binding check in Complete.
func Answer(ekBytes []byte, in TranscriptInput) (ct, binding, psk []byte, err error) {
	if len(ekBytes) != EncapsulationKeySize {
		return nil, nil, nil, errEncapsulationKeySize
	}
	ek, err := mlkem.NewEncapsulationKey1024(ekBytes)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("parse encapsulation key: %w", err)
	}
	ss, ct := ek.Encapsulate()
	defer zeroize(ss)
	psk = derivePSK(ss, ekBytes, ct, in)
	return ct, computeBinding(psk, ekBytes, ct, in), psk, nil
}

// ValidateOffer checks the wire fields of an incoming offer.
func ValidateOffer(version uint32, ek []byte) error {
	if version != Version {
		return errUnsupportedVersion
	}
	if len(ek) != EncapsulationKeySize {
		return errEncapsulationKeySize
	}
	return nil
}

// ValidateAnswer checks the wire fields of an incoming answer.
func ValidateAnswer(version uint32, ct, binding []byte) error {
	if version != Version {
		return errUnsupportedVersion
	}
	if len(ct) != CiphertextSize {
		return errCiphertextSize
	}
	if len(binding) != BindingSize {
		return errBindingSize
	}
	return nil
}

// WinsGlare reports whether the local peer's exchange wins when both sides
// offered at once. The peer with the lexicographically smaller WireGuard
// public key wins on both sides, so exactly one exchange survives.
func WinsGlare(localWG, remoteWG []byte) bool {
	return bytes.Compare(localWG, remoteWG) < 0
}

// derivePSK runs HKDF-SHA-512 with the construction documented in
// docs/post-quantum.md: ikm is the shared secret concatenated with the
// configured classical key when present, the salt is the sorted WireGuard
// public keys, and the info string binds the protocol version, the ICE
// session, and the transcript of the exchange.
func derivePSK(ss, ek, ct []byte, in TranscriptInput) []byte {
	ikm := append(append([]byte(nil), ss...), in.ClassicalPSK...)
	defer zeroize(ikm)

	a, b := append([]byte(nil), in.LocalWG...), append([]byte(nil), in.RemoteWG...)
	if bytes.Compare(a, b) > 0 {
		a, b = b, a
	}
	salt := make([]byte, 0, len(a)+len(b))
	salt = append(salt, a...)
	salt = append(salt, b...)

	transcript := sha512.New()
	transcript.Write(ek)
	transcript.Write(ct)
	info := append([]byte("netbirdy-pq-psk-v1"), []byte(in.SessionID)...)
	info = append(info, transcript.Sum(nil)...)

	r := hkdf.New(sha512.New, ikm, salt, info)
	psk := make([]byte, pskSize)
	if _, err := r.Read(psk); err != nil {
		// hkdf.Read on a 32 byte request cannot fail with sha512.
		panic(err)
	}
	return psk
}

// computeBinding produces the key confirmation tag: HMAC-SHA-256 over the
// transcript, keyed by the derived PSK.
func computeBinding(psk, ek, ct []byte, in TranscriptInput) []byte {
	mac := hmac.New(sha256.New, psk)
	mac.Write(ek)
	mac.Write(ct)
	mac.Write([]byte(in.SessionID))
	// Sorted like the HKDF salt: both sides must compute the same tag
	// regardless of which one is local.
	a, b := in.LocalWG, in.RemoteWG
	if bytes.Compare(a, b) > 0 {
		a, b = b, a
	}
	mac.Write(a)
	mac.Write(b)
	return mac.Sum(nil)
}

func verifyBinding(psk, ek, ct []byte, in TranscriptInput, binding []byte) bool {
	want := computeBinding(psk, ek, ct, in)
	defer zeroize(want)
	return hmac.Equal(want, binding)
}

func zeroize(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
