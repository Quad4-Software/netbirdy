package client

import (
	"net"
	"testing"
	"time"

	messages "github.com/netbirdio/netbird/shared/relay/messages"
	log "github.com/sirupsen/logrus"
)

type discardConn struct{}

func (discardConn) Read(b []byte) (int, error)         { return 0, net.ErrClosed }
func (discardConn) Write(b []byte) (int, error)        { return len(b), nil }
func (discardConn) Close() error                       { return nil }
func (discardConn) LocalAddr() net.Addr                { return nil }
func (discardConn) RemoteAddr() net.Addr               { return nil }
func (discardConn) SetDeadline(t time.Time) error      { return nil }
func (discardConn) SetReadDeadline(t time.Time) error  { return nil }
func (discardConn) SetWriteDeadline(t time.Time) error { return nil }

// BenchmarkWriteTo measures the per-packet cost of the relay client send path:
// marshal plus the synchronous conn write.
func BenchmarkWriteTo(b *testing.B) {
	var dstID messages.PeerID
	copy(dstID[:], []byte("01234567890123456789012345678901"))
	containerRef := &connContainer{}
	s := &session{
		log:     log.WithField("test", "bench"),
		conn:    discardConn{},
		conns:   map[messages.PeerID]*connContainer{dstID: containerRef},
		encoder: messages.NewEncoder(messages.CurrentProtocolVersion, 0),
	}
	payload := make([]byte, 1200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.writeTo(containerRef, dstID, payload); err != nil {
			b.Fatal(err)
		}
	}
}
