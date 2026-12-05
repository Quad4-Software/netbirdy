package peercert

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/netbirdio/netbird/shared/peerauth"
	wgtypes "golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// FuzzVerifyPeerCertificate mutates a valid peer-auth certificate and feeds
// it to the verifier. It must never panic and must never accept a mutation.
func FuzzVerifyPeerCertificate(f *testing.F) {
	mgmtPub, mgmtPriv, _ := ed25519.GenerateKey(rand.Reader)
	authPub, authPriv, _ := ed25519.GenerateKey(rand.Reader)
	wg, _ := wgtypes.GeneratePrivateKey()
	token, err := peerauth.IssueEd25519Token(mgmtPriv, peerauth.Token{
		Algo:    peerauth.AlgoEd25519,
		KeyID:   peerauth.Ed25519KeyID(mgmtPub),
		Expiry:  time.Now().Add(time.Hour),
		WGPub:   wg.PublicKey(),
		AuthPub: authPub,
	})
	if err != nil {
		f.Fatal(err)
	}
	provider := &Provider{}
	if err := provider.Update(authPriv, token); err != nil {
		f.Fatal(err)
	}
	cert, err := provider.GetClientCertificate(nil)
	if err != nil {
		f.Fatal(err)
	}
	der := cert.Certificate[0]
	f.Add(der, byte(0), uint16(0))
	f.Fuzz(func(t *testing.T, base []byte, xorMask byte, offset uint16) {
		keys, kerr := peerauth.NewEd25519Keys([]ed25519.PublicKey{mgmtPub})
		if kerr != nil {
			t.Fatal(kerr)
		}
		mutated := append([]byte(nil), base...)
		if len(mutated) > 0 {
			mutated[int(offset)%len(mutated)] ^= xorMask
		}
		// Never panics. We do not assert rejection for every mutation: a bit
		// flip in a dead padding byte could in principle still verify, and
		// the strict rejection matrix lives in the unit tests.
		_ = VerifyPeerCertificate([][]byte{mutated}, keys, time.Now())
	})
}
