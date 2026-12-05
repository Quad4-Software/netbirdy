package client

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/netbirdio/netbird/client/iface"
	"github.com/netbirdio/netbird/relay/server"
	hmac "github.com/netbirdio/netbird/shared/relay/auth/hmac"
)

// TestSoakConnectCycles runs 10000 connect/disconnect cycles against a real
// in-process relay server and records goroutine and heap trends. It is a
// soak test: it only runs with NB_SOAK=1.
//
//	NB_SOAK=1 go test -run TestSoakConnectCycles ./shared/relay/client/ -v
func TestSoakConnectCycles(t *testing.T) {
	if os.Getenv("NB_SOAK") != "1" {
		t.Skip("soak test, set NB_SOAK=1 to run")
	}
	ctx := context.Background()
	serverCfg := newClientTestServerConfig("127.0.0.1:51198")
	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Listen(server.ListenerConfig{Address: "127.0.0.1:51198"}) }()
	defer func() { _ = srv.Shutdown(ctx) }()
	time.Sleep(300 * time.Millisecond)

	cycles := 10000
	type sample struct {
		cycle      int
		goroutines int
		heapInuse  uint64
	}
	var samples []sample
	record := func(cycle int) {
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		samples = append(samples, sample{cycle, runtime.NumGoroutine(), ms.HeapInuse})
	}

	connect := func() {
		store := &hmac.TokenStore{}
		c := NewClient(serverCfg.ExposedAddress, store, "soakpeer", iface.DefaultMTU)
		if err := c.Connect(ctx); err == nil {
			_ = c.Close()
		}
	}
	for i := 0; i < 200; i++ {
		connect()
	}
	record(0)
	baseline := samples[0]

	for i := 1; i <= cycles; i++ {
		connect()
		if i%2000 == 0 {
			record(i)
			t.Logf("cycle %d: goroutines=%d heapInuse=%d", i, samples[len(samples)-1].goroutines, samples[len(samples)-1].heapInuse)
		}
	}

	// let teardown settle, polling like the leak test
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= baseline.goroutines+8 {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	finalG := runtime.NumGoroutine()
	t.Logf("final: goroutines baseline=%d final=%d, heapInuse baseline=%d final=%d",
		baseline.goroutines, finalG, baseline.heapInuse, ms.HeapInuse)
	if finalG-baseline.goroutines > 8 {
		t.Errorf("goroutines grew by %d over %d cycles", finalG-baseline.goroutines, cycles)
	}
	// Heap must not grow linearly with cycles: allow a flat 4 MiB of slack for
	// caches warmed up during the run.
	if ms.HeapInuse > baseline.heapInuse+4*1024*1024 {
		t.Errorf("heap in use grew by %d bytes over %d cycles", ms.HeapInuse-baseline.heapInuse, cycles)
	}
}
