package peer

import (
	"bytes"
	"sync"

	log "github.com/sirupsen/logrus"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/netbirdio/netbird/client/internal/pqpsk"
)

// PQPSKMode selects when the built-in post-quantum preshared key exchange
// protects a peer connection.
type PQPSKMode string

const (
	// PQPSKModeAuto runs the exchange when both sides support it and connects
	// classically against peers that never advertise support.
	PQPSKModeAuto PQPSKMode = "auto"
	// PQPSKModeOff disables the exchange entirely.
	PQPSKModeOff PQPSKMode = "off"
	// PQPSKModeRequire refuses to configure a peer that cannot complete the
	// exchange.
	PQPSKModeRequire PQPSKMode = "require"
)

// protection method names reported in the peer status.
const (
	pqProtectionNone             = "none"
	pqProtectionRosenpass        = "rosenpass"
	pqProtectionBuiltinMLKEM1024 = "built-in ML-KEM-1024"
)

// pqSession orchestrates one built-in post-quantum PSK exchange for one peer
// connection: who offers, who answers, how glare resolves, and when the
// derived key may be programmed. All methods are safe for concurrent use;
// the handshaker goroutine and the engine loop both reach it.
type pqSession struct {
	mu sync.Mutex

	log          *log.Entry
	mode         PQPSKMode
	localWG      []byte
	remoteWG     []byte
	classicalPSK []byte

	// offer is the pending local exchange half, kept until Complete or a
	// restart. The encapsulation key may ride in several retransmitted
	// offers; the decapsulation key completes exactly once.
	offer *pqpsk.Offer
	// offerSession is the ICE session id the offer carrying the current
	// encapsulation key was bound to.
	offerSession string

	// psk is the derived key once the exchange completed on this side.
	psk       []byte
	completed bool

	// answeredEK, answeredCT, and answeredBinding cache the answer this side
	// produced as answerer. A retransmitted or replayed offer carrying the
	// same encapsulation key gets the same answer back instead of a fresh
	// encapsulation: re-encapsulating would overwrite the confirmed key with
	// one the peer never learns, stranding the tunnel. A different key means
	// the peer genuinely restarted its exchange and gets a fresh answer.
	answeredEK      []byte
	answeredCT      []byte
	answeredBinding []byte

	// remoteAdvertised latches when the peer sends exchange material even
	// once. After that the connection never falls back to a classical-only
	// key, because a network attacker could strip the protection by dropping
	// exchange messages otherwise.
	remoteAdvertised bool
	warnedFallback   bool
}

// newPQSession builds the orchestration state for one peer connection. The
// WireGuard keys are the raw public key bytes of both sides; the classical
// PSK, when configured, is mixed into the derivation so the result is never
// weaker than the classical configuration.
func newPQSession(log *log.Entry, mode PQPSKMode, localWG, remoteWG, classicalPSK []byte) *pqSession {
	return &pqSession{
		log:          log,
		mode:         mode,
		localWG:      localWG,
		remoteWG:     remoteWG,
		classicalPSK: classicalPSK,
	}
}

func (s *pqSession) transcript(sessionID string) pqpsk.TranscriptInput {
	return pqpsk.TranscriptInput{
		SessionID:    sessionID,
		LocalWG:      s.localWG,
		RemoteWG:     s.remoteWG,
		ClassicalPSK: s.classicalPSK,
	}
}

// outgoingOfferMaterial returns the encapsulation key material for an
// outgoing offer, generating the ephemeral key pair lazily so retransmitted
// offers within one session carry the same key. Returns nil when the
// exchange is off or already done.
func (s *pqSession) outgoingOfferMaterial(sessionID string) *PQPSKMaterial {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mode == PQPSKModeOff || s.completed {
		return nil
	}
	if s.offer == nil {
		offer, err := pqpsk.NewOffer()
		if err != nil {
			s.log.Errorf("failed to generate the post-quantum exchange key pair: %v", err)
			return nil
		}
		s.offer = offer
		s.offerSession = sessionID
	}
	return &PQPSKMaterial{
		Version:          pqpsk.Version,
		EncapsulationKey: s.offer.EncapsulationKey(),
	}
}

// onRemoteOffer processes the material of a received offer and returns the
// answer material to include in the answer, or nil when this exchange does
// not proceed. Glare resolves here: with a pending local offer and the
// lexicographically smaller local key, the local exchange wins and the
// remote offer is ignored; otherwise the local offer is discarded and the
// remote one is answered. The answerer derives the key here, before the
// answer leaves, so programming it never depends on further messages.
func (s *pqSession) onRemoteOffer(offer *OfferAnswer) *PQPSKMaterial {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mode == PQPSKModeOff {
		return nil
	}
	m := offer.PQPSK
	if m == nil {
		return nil
	}
	if !s.remoteAdvertised {
		s.remoteAdvertised = true
		s.log.Infof("peer supports the built-in post-quantum preshared key exchange")
	}
	if err := pqpsk.ValidateOffer(m.Version, m.EncapsulationKey); err != nil {
		s.log.Warnf("refused malformed post-quantum offer material: %v", err)
		return nil
	}
	if s.offer != nil && pqpsk.WinsGlare(s.localWG, s.remoteWG) {
		s.log.Debugf("post-quantum glare: the local exchange wins, ignoring the remote offer material")
		return nil
	}
	if s.offer != nil {
		s.log.Debugf("post-quantum glare: the remote exchange wins, discarding the local offer")
		s.offer.Discard()
		s.offer = nil
	}

	if s.completed && bytes.Equal(s.answeredEK, m.EncapsulationKey) && len(s.answeredCT) > 0 {
		s.log.Debugf("retransmitted or replayed post-quantum offer, resending the original answer")
		return &PQPSKMaterial{
			Version:    pqpsk.Version,
			Ciphertext: s.answeredCT,
			Binding:    s.answeredBinding,
		}
	}

	sessionID := sessionIDString(offer.SessionID)
	ct, binding, psk, err := pqpsk.Answer(m.EncapsulationKey, s.transcript(sessionID))
	if err != nil {
		s.log.Warnf("post-quantum encapsulation failed: %v", err)
		return nil
	}
	s.psk = psk
	s.completed = true
	s.answeredEK = append([]byte(nil), m.EncapsulationKey...)
	s.answeredCT = ct
	s.answeredBinding = binding
	return &PQPSKMaterial{
		Version:    pqpsk.Version,
		Ciphertext: ct,
		Binding:    binding,
	}
}

// onRemoteAnswer processes the material of a received answer and completes
// the pending local exchange. A mismatch, a replay, or a tampered ciphertext
// is detected by the key confirmation inside Complete: nothing is programmed
// and the exchange can be retried.
func (s *pqSession) onRemoteAnswer(answer *OfferAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mode == PQPSKModeOff {
		return
	}
	m := answer.PQPSK
	if m == nil {
		return
	}
	if !s.remoteAdvertised {
		s.remoteAdvertised = true
		s.log.Infof("peer supports the built-in post-quantum preshared key exchange")
	}
	if s.offer == nil {
		s.log.Debugf("post-quantum answer material without a pending offer, ignoring")
		return
	}
	if err := pqpsk.ValidateAnswer(m.Version, m.Ciphertext, m.Binding); err != nil {
		s.log.Warnf("refused malformed post-quantum answer material: %v", err)
		return
	}
	psk, err := s.offer.Complete(m.Ciphertext, m.Binding, s.transcript(s.offerSession))
	s.offer = nil
	if err != nil {
		s.log.Warnf("post-quantum key confirmation failed, no key programmed: %v", err)
		return
	}
	s.psk = psk
	s.completed = true
	s.log.Infof("post-quantum preshared key exchange completed")
}

// restart discards the pending exchange state so the next outgoing offer
// starts fresh, used when the exchange must be retried after a failure or a
// WireGuard handshake timeout.
func (s *pqSession) restart() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.offer != nil {
		s.offer.Discard()
		s.offer = nil
	}
}

// key returns the derived key once the exchange completed, nil otherwise.
// The caller must copy it before use because the session retains ownership.
func (s *pqSession) key() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.psk
}

// endpointGate decides what may happen when a transport path becomes ready
// and the WireGuard endpoint is about to be configured. It returns the key
// to program, or nil with ok=false when the endpoint must not be configured
// at all: required mode without a completed exchange, or a peer that
// advertised support but has not finished the exchange, because configuring
// a classical key then would be the downgrade the design forbids.
func (s *pqSession) endpointGate() (key *wgtypes.Key, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mode == PQPSKModeOff {
		return nil, true
	}
	if s.completed && s.psk != nil {
		wgKey, err := wgtypes.NewKey(s.psk)
		if err != nil {
			s.log.Errorf("derived post-quantum key is invalid: %v", err)
			return nil, false
		}
		return &wgKey, true
	}
	if s.mode == PQPSKModeRequire {
		s.log.Errorf("post-quantum mode is require and the exchange has not completed, refusing to configure the peer")
		return nil, false
	}
	if s.remoteAdvertised {
		s.log.Warnf("peer advertised post-quantum support but the exchange has not completed, not downgrading to a classical key")
		return nil, false
	}
	if !s.warnedFallback {
		s.warnedFallback = true
		s.log.Warnf("peer does not support the post-quantum preshared key exchange, tunnel is not quantum-protected")
	}
	// nil key with ok=true: the caller falls through to the classical
	// configured key handling.
	return nil, true
}

// sessionIDString flattens the optional session id for the transcript.
func sessionIDString(sid *ICESessionID) string {
	if sid == nil {
		return ""
	}
	return string(*sid)
}
