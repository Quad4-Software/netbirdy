package peer

import (
	"bytes"
	"fmt"
	"math/rand"
	"testing"
)

// pqChaosReoffer re-injects the current offer of every incomplete side that
// has no offer in flight, modelling the connection-level re-offer that the
// transport retry machinery performs while the exchange is incomplete.
func pqChaosReoffer(sessions []*pqSession, inflight []pqChaosMsg) []pqChaosMsg {
	for sender, sess := range sessions {
		if sess.key() != nil {
			continue
		}
		hasOffer := false
		for _, m := range inflight {
			if m.offer && m.sender == sender {
				hasOffer = true
				break
			}
		}
		if hasOffer {
			continue
		}
		if oa := pqOfferFrom(sess); oa != nil {
			inflight = append(inflight, pqChaosMsg{offer: true, oa: oa, sender: sender})
		}
	}
	return inflight
}

// pqChaosMsg is one in-flight signal message in the chaos harness.
type pqChaosMsg struct {
	offer  bool // false means answer
	oa     *OfferAnswer
	sender int // 0 alice, 1 bob
}

// TestPQSessionChaosConverges drives thousands of seeded exchange runs with
// randomly reordered, duplicated, and dropped messages, then flushes the
// remainder. The invariants: whenever both sides completed they hold the
// same key, no side ever programs one the other does not share, and after
// the flush every run converges to a completed exchange on both sides.
func TestPQSessionChaosConverges(t *testing.T) {
	const runs = 200
	for seed := int64(0); seed < runs; seed++ {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewSource(seed))
			small, large := pqTestKeys(t)
			alice := newPQSession(pqTestLog(), PQPSKModeAuto, small, large, nil)
			bob := newPQSession(pqTestLog(), PQPSKModeAuto, large, small, nil)
			sessions := []*pqSession{alice, bob}

			// Both sides offer at slightly different times, as happens in
			// glare, then messages cross in disorder.
			var queue []pqChaosMsg
			push := func(sender int, offer bool, oa *OfferAnswer) {
				if oa == nil {
					return
				}
				queue = append(queue, pqChaosMsg{offer: offer, oa: oa, sender: sender})
			}

			push(0, true, pqOfferFrom(alice))
			push(1, true, pqOfferFrom(bob))

			// Shuffle delivery rounds: each round every queued message is
			// delivered, dropped, or duplicated in random order, and answers
			// produced by delivery enqueue themselves.
			for round := 0; round < 12; round++ {
				rng.Shuffle(len(queue), func(i, j int) { queue[i], queue[j] = queue[j], queue[i] })
				var next []pqChaosMsg
				for _, m := range queue {
					switch r := rng.Intn(10); {
					case r < 2 && round < 8:
						// dropped; retransmit logic re-enqueues below
					case r < 4:
						// duplicated
						next = append(next, m, m)
					default:
						next = append(next, m)
					}
				}
				queue = next

				var inflight []pqChaosMsg
				for _, m := range queue {
					receiver := sessions[1-m.sender]
					if m.offer {
						mat := receiver.onRemoteOffer(m.oa)
						if mat != nil {
							inflight = append(inflight, pqChaosMsg{offer: false, oa: &OfferAnswer{PQPSK: mat}, sender: 1 - m.sender})
						}
					} else {
						receiver.onRemoteAnswer(m.oa)
					}
				}
				// unanswered offers retransmit, mimicking the connection
				// re-offer logic, while pending answers fly on
				for _, m := range queue {
					if m.offer && sessions[m.sender].key() == nil {
						inflight = append(inflight, m)
					}
				}
				inflight = pqChaosReoffer(sessions, inflight)
				queue = inflight
			}

			// Final flush: deliver everything honestly until quiescent.
			for steps := 0; steps < 20 && len(queue) > 0; steps++ {
				var inflight []pqChaosMsg
				for _, m := range queue {
					receiver := sessions[1-m.sender]
					if m.offer {
						mat := receiver.onRemoteOffer(m.oa)
						if mat != nil {
							inflight = append(inflight, pqChaosMsg{offer: false, oa: &OfferAnswer{PQPSK: mat}, sender: 1 - m.sender})
						}
					} else {
						receiver.onRemoteAnswer(m.oa)
					}
				}
				for _, m := range queue {
					if m.offer && sessions[m.sender].key() == nil {
						inflight = append(inflight, m)
					}
				}
				inflight = pqChaosReoffer(sessions, inflight)
				queue = inflight
			}

			ka, kb := alice.key(), bob.key()
			if (ka == nil) != (kb == nil) {
				t.Fatalf("seed %d: exactly one side holds a key (alice %t, bob %t)", seed, ka != nil, kb != nil)
			}
			if ka == nil {
				t.Fatalf("seed %d: the exchange did not converge after the flush", seed)
			}
			if !bytes.Equal(ka, kb) {
				t.Fatalf("seed %d: sides derived different keys", seed)
			}
		})
	}
}
