package pqpsk_test

// The proof that the exchange protects a real tunnel: two in-process
// wireguard-go devices over an in-memory bind, programmed with the keys the
// exchange derives, must pass traffic when both sides derive the same key and
// must not handshakes when the keys differ. The second property is what makes
// the consistency rules of the connection integration matter at all.

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/netbirdio/wireguard-go/conn"
	"github.com/netbirdio/wireguard-go/device"
	"github.com/netbirdio/wireguard-go/tun/tuntest"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/netbirdio/netbird/client/internal/pqpsk"
)

type tunnelEnd struct {
	tun *tuntest.ChannelTUN
	dev *device.Device
	ip  netip.Addr
	pub wgtypes.Key
}

func uapiCfg(pairs ...string) string {
	var buf bytes.Buffer
	for i, s := range pairs {
		buf.WriteString(s)
		sep := byte('\n')
		if i%2 == 0 {
			sep = '='
		}
		buf.WriteByte(sep)
	}
	return buf.String()
}

// freeUDPPort reserves a loopback UDP port long enough to read its number,
// then releases it for the device to bind. A tiny race with other tests is
// acceptable on loopback; a collision fails the test loudly, never silently.
func freeUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	port := c.LocalAddr().(*net.UDPAddr).Port
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

// newTunnelPair brings up two wireguard-go devices talking over real loopback
// UDP, the same arrangement the wireguard-go ping tests use. pskA and pskB
// are the hex-encoded preshared keys programmed on each side, empty for none.
func newTunnelPair(t *testing.T, pskA, pskB string) (a, b tunnelEnd, pubA, pubB wgtypes.Key) {
	t.Helper()

	keyA, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	keyB, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	pubA, pubB = keyA.PublicKey(), keyB.PublicKey()
	portA, portB := freeUDPPort(t), freeUDPPort(t)

	peerLine := func(self, other wgtypes.Key, peerIP string, selfPort, otherPort int, psk string) string {
		cfg := uapiCfg(
			"private_key", hex.EncodeToString(self[:]),
			"listen_port", fmt.Sprintf("%d", selfPort),
			"replace_peers", "true",
			"public_key", hex.EncodeToString(other[:]),
			"protocol_version", "1",
			"replace_allowed_ips", "true",
			"allowed_ip", peerIP+"/32",
		)
		ep := uapiCfg(
			"public_key", hex.EncodeToString(other[:]),
			"endpoint", fmt.Sprintf("127.0.0.1:%d", otherPort),
		)
		if psk != "" {
			ep += uapiCfg(
				"public_key", hex.EncodeToString(other[:]),
				"preshared_key", psk,
			)
		}
		return cfg + ep
	}

	ends := make([]tunnelEnd, 2)
	keys := []wgtypes.Key{keyA, keyB}
	others := []wgtypes.Key{pubB, pubA}
	psks := []string{pskA, pskB}
	ports := []int{portA, portB}
	for i := range ends {
		ip := netip.AddrFrom4([4]byte{1, 0, 0, byte(i + 1)})
		ends[i] = tunnelEnd{
			tun: tuntest.NewChannelTUN(),
			ip:  ip,
		}
		ends[i].dev = device.NewDevice(ends[i].tun.TUN(), conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, fmt.Sprintf("dev%d: ", i)))
		peerIP := netip.AddrFrom4([4]byte{1, 0, 0, byte((i^1) + 1)}).String()
		if err := ends[i].dev.IpcSet(peerLine(keys[i], others[i], peerIP, ports[i], ports[i^1], psks[i])); err != nil {
			t.Fatalf("configure device %d: %v", i, err)
		}
		if err := ends[i].dev.Up(); err != nil {
			t.Fatalf("bring up device %d: %v", i, err)
		}
		i := i
		t.Cleanup(func() { ends[i].dev.Close() })
	}
	return ends[0], ends[1], pubA, pubB
}

// ping asserts whether one ICMP echo transits the tunnel within the timeout.
func pingReaches(t *testing.T, from, to tunnelEnd, timeout time.Duration) bool {
	t.Helper()
	msg := tuntest.Ping(from.ip, to.ip)
	to.tun.Outbound <- msg
	deadline := time.After(timeout)
	for {
		select {
		case got := <-from.tun.Inbound:
			if bytes.Equal(got, msg) {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

// TestTunnelProofEqualPSKTransits is the baseline: no preshared key at all
// transits, and the same key on both sides transits.
func TestTunnelProofEqualPSKTransits(t *testing.T) {
	psk, err := wgtypes.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	pskHex := hex.EncodeToString(psk[:])

	a, b, _, _ := newTunnelPair(t, "", "")
	if !pingReaches(t, b, a, 5*time.Second) {
		t.Fatal("baseline tunnel without preshared key must transit")
	}

	a, b, _, _ = newTunnelPair(t, pskHex, pskHex)
	if !pingReaches(t, b, a, 5*time.Second) {
		t.Fatal("tunnel with equal preshared keys must transit")
	}
}

// TestTunnelProofMismatchedPSKFails is the failure mode the whole consistency
// design exists to prevent: with different keys the handshake does not
// complete and no traffic flows. The negative control proves the positive
// test would notice a broken tunnel.
func TestTunnelProofMismatchedPSKFails(t *testing.T) {
	pskA, err := wgtypes.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	pskB, err := wgtypes.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	a, b, _, _ := newTunnelPair(t, hex.EncodeToString(pskA[:]), hex.EncodeToString(pskB[:]))
	if pingReaches(t, b, a, 2*time.Second) {
		t.Fatal("tunnel with mismatched preshared keys must not transit")
	}
}

// TestTunnelProofExchangeKeysTransite is the end-to-end proof: the two halves
// of the real exchange, driven through the simulated signal path, derive keys
// that a real WireGuard tunnel accepts on both sides.
func TestTunnelProofExchangeKeysTransite(t *testing.T) {
	// Stand-in device keys for the exchange transcript; the tunnel pair uses
	// its own, but the binding inputs must match what the connection layer
	// would feed.
	keyA, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	keyB, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	pubA, pubB := keyA.PublicKey(), keyB.PublicKey()

	inA := pqpsk.TranscriptInput{SessionID: "proof-session", LocalWG: pubA[:], RemoteWG: pubB[:]}
	inB := pqpsk.TranscriptInput{SessionID: "proof-session", LocalWG: pubB[:], RemoteWG: pubA[:]}

	offer, err := pqpsk.NewOffer()
	if err != nil {
		t.Fatal(err)
	}
	ct, binding, pskB2, err := pqpsk.Answer(offer.EncapsulationKey(), inB)
	if err != nil {
		t.Fatal(err)
	}
	pskA2, err := offer.Complete(ct, binding, inA)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pskA2, pskB2) {
		t.Fatal("the exchange must derive the same key on both sides")
	}

	a, b, _, _ := newTunnelPair(t, hex.EncodeToString(pskA2), hex.EncodeToString(pskB2))
	if !pingReaches(t, b, a, 5*time.Second) {
		t.Fatal("tunnel programmed with the exchange keys must transit")
	}
	if !pingReaches(t, a, b, 5*time.Second) {
		t.Fatal("tunnel programmed with the exchange keys must transit in both directions")
	}
}
