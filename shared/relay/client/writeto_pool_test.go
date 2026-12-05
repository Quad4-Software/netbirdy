package client

import (
	"net"
	"sync"
	"testing"
	"time"

	messages "github.com/netbirdio/netbird/shared/relay/messages"
	log "github.com/sirupsen/logrus"
)

// captureConn records a copy of every frame at the moment Write is called.
type captureConn struct {
	mu     sync.Mutex
	frames [][]byte
}

func (c *captureConn) Read(b []byte) (int, error) { return 0, net.ErrClosed }
func (c *captureConn) Write(b []byte) (int, error) {
	cp := append([]byte(nil), b...)
	c.mu.Lock()
	c.frames = append(c.frames, cp)
	c.mu.Unlock()
	return len(b), nil
}
func (c *captureConn) Close() error                       { return nil }
func (c *captureConn) LocalAddr() net.Addr                { return nil }
func (c *captureConn) RemoteAddr() net.Addr               { return nil }
func (c *captureConn) SetDeadline(t time.Time) error      { return nil }
func (c *captureConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *captureConn) SetWriteDeadline(t time.Time) error { return nil }

// TestWriteToPoolNeverCorruptsInFlightFrames proves the recycled buffer is
// only reused after Write returned: every frame captured inside Write must
// decode to exactly the payload that writeTo was given, across many
// sequential and concurrent writes of distinct payloads.
func TestWriteToPoolNeverCorruptsInFlightFrames(t *testing.T) {
	var dstID messages.PeerID
	copy(dstID[:], []byte("01234567890123456789012345678901"))
	conn := &captureConn{}
	containerRef := &connContainer{}
	s := &session{
		log:     log.WithField("test", "pool"),
		conn:    conn,
		conns:   map[messages.PeerID]*connContainer{dstID: containerRef},
		encoder: messages.NewEncoder(messages.CurrentProtocolVersion, 0),
	}

	const writes = 500
	payloads := make([][]byte, writes)
	var wg sync.WaitGroup
	for i := 0; i < writes; i++ {
		payload := []byte{byte(i), byte(i >> 8), 'x', 'y', 'z'}
		payloads[i] = payload
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.writeTo(containerRef, dstID, payload); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.frames) != writes {
		t.Fatalf("captured %d frames, want %d", len(conn.frames), writes)
	}
	seen := make(map[[2]byte]bool)
	for i, frame := range conn.frames {
		_, payload, err := messages.UnmarshalTransportMsg(frame)
		if err != nil {
			t.Fatalf("frame %d does not decode: %v", i, err)
		}
		if len(payload) != 5 || payload[2] != 'x' {
			t.Fatalf("frame %d payload corrupted: %v", i, payload)
		}
		key := [2]byte{payload[0], payload[1]}
		seen[key] = true
	}
	if len(seen) != writes {
		t.Fatalf("only %d distinct payloads survived out of %d writes", len(seen), writes)
	}
}
