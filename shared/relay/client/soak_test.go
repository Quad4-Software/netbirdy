package client

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sort"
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

// TestSoakConcurrentConnects measures connect latency percentiles with a few
// hundred concurrent clients against a real in-process relay server, holds
// the connections open, and watches the goroutine and heap trend while they
// idle. It only runs with NB_SOAK=1; the client count is deliberately modest
// so the test stays light enough for a shared machine:
//
//	NB_SOAK=1 go test -run TestSoakConcurrentConnects ./shared/relay/client/ -v
func TestSoakConcurrentConnects(t *testing.T) {
	if os.Getenv("NB_SOAK") != "1" {
		t.Skip("soak test, set NB_SOAK=1 to run")
	}
	ctx := context.Background()
	serverCfg := newClientTestServerConfig("127.0.0.1:51199")
	srv, err := server.NewServer(serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Listen(server.ListenerConfig{Address: "127.0.0.1:51199"}) }()
	defer func() { _ = srv.Shutdown(ctx) }()
	time.Sleep(300 * time.Millisecond)

	const clients = 200
	type result struct {
		latency time.Duration
		err     error
	}
	results := make(chan result, clients)
	clientsCh := make(chan *Client, clients)

	runtime.GC()
	var msBefore runtime.MemStats
	runtime.ReadMemStats(&msBefore)
	gBefore := runtime.NumGoroutine()

	start := time.Now()
	for i := 0; i < clients; i++ {
		go func(i int) {
			store := &hmac.TokenStore{}
			c := NewClient(serverCfg.ExposedAddress, store, fmt.Sprintf("soakpeer-%d", i), iface.DefaultMTU)
			t0 := time.Now()
			err := c.Connect(ctx)
			if err == nil {
				clientsCh <- c
			}
			results <- result{time.Since(t0), err}
		}(i)
	}

	var latencies []time.Duration
	failures := 0
	for i := 0; i < clients; i++ {
		r := <-results
		if r.err != nil {
			failures++
			continue
		}
		latencies = append(latencies, r.latency)
	}
	connectWall := time.Since(start)
	if len(latencies) == 0 {
		t.Fatalf("every concurrent connect failed")
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p50 := latencies[len(latencies)/2]
	p99 := latencies[len(latencies)*99/100]
	t.Logf("concurrent clients=%d failures=%d wall=%s p50=%s p99=%s max=%s",
		clients, failures, connectWall, p50, p99, latencies[len(latencies)-1])

	// hold the connections and watch the idle trend
	time.Sleep(30 * time.Second)
	runtime.GC()
	var msIdle runtime.MemStats
	runtime.ReadMemStats(&msIdle)
	t.Logf("idle 30s: goroutines %d->%d heapInuse %d->%d bytes",
		gBefore, runtime.NumGoroutine(), msBefore.HeapInuse, msIdle.HeapInuse)

	for i := 0; i < len(latencies); i++ {
		c := <-clientsCh
		_ = c.Close()
	}
	if failures > clients/20 {
		t.Errorf("%d of %d concurrent connects failed", failures, clients)
	}
}
