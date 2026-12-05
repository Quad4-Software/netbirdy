package client

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/netbirdio/netbird/client/iface"
	"github.com/netbirdio/netbird/relay/server"
	hmac "github.com/netbirdio/netbird/shared/relay/auth/hmac"
)

// TestClientConnectCyclesDoNotLeakGoroutines connects and closes a real relay
// client many times and compares the goroutine count before and after.
func TestClientConnectCyclesDoNotLeakGoroutines(t *testing.T) {
	ctx := context.Background()
	serverCfg := newClientTestServerConfig("127.0.0.1:51199")
	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Listen(server.ListenerConfig{Address: "127.0.0.1:51199"}) }()
	defer func() { _ = srv.Shutdown(ctx) }()
	time.Sleep(200 * time.Millisecond)

	cycles := 200
	connect := func() {
		store := &hmac.TokenStore{}
		c := NewClient(serverCfg.ExposedAddress, store, "cyclepeer", iface.DefaultMTU)
		if err := c.Connect(ctx); err == nil {
			_ = c.Close()
		}
	}
	// warm up so one-time lazy initialization does not count
	for i := 0; i < 10; i++ {
		connect()
	}
	runtime.GC()
	time.Sleep(200 * time.Millisecond)
	before := runtime.NumGoroutine()
	for i := 0; i < cycles; i++ {
		connect()
	}
	// Teardown is asynchronous, and under a loaded machine (the full suite
	// runs packages in parallel) it can lag far behind the last Close. Poll
	// until the count settles instead of measuring at one fixed instant.
	runtime.GC()
	after := runtime.NumGoroutine()
	settled := after
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(300 * time.Millisecond)
		runtime.GC()
		settled = runtime.NumGoroutine()
		if settled <= before+8 {
			break
		}
	}
	after = settled
	t.Logf("goroutines before=%d after=%d over %d cycles", before, after, cycles)
	if after-before > 8 {
		t.Errorf("goroutine count grew by %d over %d connect/close cycles", after-before, cycles)
	}
}
