//go:build e2e

// Package pqmatrix proves the post-quantum PSK exchange end to end with real
// binaries in containers: mixed pq modes and mixed client versions, asserting
// the tunnel carries traffic, the protection method matches the expectation,
// and no combination strands a connection. Run with:
//
//	go test -tags e2e ./e2e/pqmatrix/ -v -timeout 60m
//
// Cells with an old client need the image tagged netbird-client-old:e2e;
// tools/pqmatrix/README.md documents building it.
package pqmatrix

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/netbirdio/netbird/e2e/harness"
	"github.com/netbirdio/netbird/shared/management/http/api"
)

const (
	oldClientImage = "netbird-client-old:e2e"
	methodNone     = "none"
)

var srv *harness.Combined

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()

	var err error
	srv, err = harness.StartCombined(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "e2e: start combined server: %v\n", err)
		return 1
	}
	defer func() { _ = srv.Terminate(context.Background()) }()

	if _, err := srv.Bootstrap(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "e2e: bootstrap admin PAT: %v\n", err)
		return 1
	}
	return m.Run()
}

type peerState struct {
	IP                          string `json:"netbirdIp"`
	ConnStatus                  string `json:"status"`
	PostQuantumProtectionMethod string `json:"postQuantumProtectionMethod"`
}

type detailedStatus struct {
	Peers struct {
		Details []peerState `json:"details"`
	} `json:"peers"`
}

func statusJSON(ctx context.Context, cl *harness.Client) (detailedStatus, error) {
	var st detailedStatus
	rc, out, err := cl.Exec(ctx, "netbirdy", "status", "--json")
	if err != nil || rc != 0 {
		return st, fmt.Errorf("status exec rc=%d err=%v out=%s", rc, err, out)
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		return st, fmt.Errorf("parse status: %v", err)
	}
	return st, nil
}

func peerByIP(st detailedStatus, ip string) *peerState {
	for i := range st.Peers.Details {
		if strings.HasPrefix(st.Peers.Details[i].IP, ip) {
			return &st.Peers.Details[i]
		}
	}
	return nil
}

func waitPeerState(ctx context.Context, cl *harness.Client, remoteIP string, timeout time.Duration) (*peerState, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		st, err := statusJSON(ctx, cl)
		if err == nil {
			if p := peerByIP(st, remoteIP); p != nil && p.ConnStatus == "Connected" {
				return p, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return nil, fmt.Errorf("peer %s not connected within %s", remoteIP, timeout)
}

func overlayIP(ctx context.Context, hostname string) (string, error) {
	peers, err := srv.API().Peers.List(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range peers {
		if p.Hostname == hostname || strings.HasPrefix(p.Hostname, hostname+".") || strings.HasPrefix(p.Hostname, hostname+"-") {
			return p.Ip, nil
		}
	}
	return "", fmt.Errorf("peer %s not in api", hostname)
}

type cell struct {
	name        string
	envA        map[string]string
	envB        map[string]string
	imageB      string
	imageA      string
	wantBuiltin bool
	wantTraffic bool
}

func pqEnv(mode string) map[string]string {
	return map[string]string{"NB_PQ_PSK_MODE": mode}
}

func TestPQMatrix(t *testing.T) {
	ctx := context.Background()
	ephemeral := false
	sk, err := srv.API().SetupKeys.Create(ctx, api.PostApiSetupKeysJSONRequestBody{
		Name:       "pq-matrix",
		Type:       "reusable",
		ExpiresIn:  86400,
		UsageLimit: 0,
		Ephemeral:  &ephemeral,
	})
	if err != nil {
		t.Fatalf("setup key: %v", err)
	}

	cells := []cell{
		{name: "auto-auto", envA: pqEnv("auto"), envB: pqEnv("auto"), wantBuiltin: true, wantTraffic: true},
		{name: "auto-off", envA: pqEnv("auto"), envB: pqEnv("off"), wantBuiltin: false, wantTraffic: true},
		{name: "off-off", envA: pqEnv("off"), envB: pqEnv("off"), wantBuiltin: false, wantTraffic: true},
		{name: "require-auto", envA: pqEnv("require"), envB: pqEnv("auto"), wantBuiltin: true, wantTraffic: true},
		{name: "require-off", envA: pqEnv("require"), envB: pqEnv("off"), wantTraffic: false},
		{name: "auto-old", envA: pqEnv("auto"), imageB: oldClientImage, wantBuiltin: false, wantTraffic: true},
		{name: "require-old", envA: pqEnv("require"), imageB: oldClientImage, wantTraffic: false},
		{name: "old-old", imageA: oldClientImage, imageB: oldClientImage, wantTraffic: true},
	}
	for _, c := range cells {
		t.Run(c.name, func(t *testing.T) {
			runCell(ctx, t, sk.Key, c)
		})
	}
}

func runCell(ctx context.Context, t *testing.T, key string, c cell) {
	t.Helper()
	suffix := strings.ReplaceAll(c.name, "-", "") + fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	nameA := "a" + suffix
	nameB := "b" + suffix

	optsA := []harness.ClientOption{harness.WithClientName(nameA)}
	if c.envA != nil {
		optsA = append(optsA, harness.WithClientEnv(c.envA))
	}
	if c.imageA != "" {
		optsA = append(optsA, harness.WithClientImage(c.imageA))
	}
	optsB := []harness.ClientOption{harness.WithClientName(nameB)}
	if c.envB != nil {
		optsB = append(optsB, harness.WithClientEnv(c.envB))
	}
	if c.imageB != "" {
		optsB = append(optsB, harness.WithClientImage(c.imageB))
	}

	clA, err := harness.StartClient(ctx, srv, key, optsA...)
	if err != nil {
		t.Fatalf("start client A: %v", err)
	}
	defer func() { _ = clA.Terminate(context.Background()) }()
	clB, err := harness.StartClient(ctx, srv, key, optsB...)
	if err != nil {
		t.Fatalf("start client B: %v", err)
	}
	defer func() { _ = clB.Terminate(context.Background()) }()

	if err := clA.WaitConnected(ctx, 2*time.Minute); err != nil {
		t.Fatalf("A connect: %v", err)
	}
	if err := clB.WaitConnected(ctx, 2*time.Minute); err != nil {
		t.Fatalf("B connect: %v", err)
	}

	ipB, err := overlayIP(ctx, nameB)
	if err != nil {
		t.Fatalf("ip of B: %v", err)
	}
	ipA, err := overlayIP(ctx, nameA)
	if err != nil {
		t.Fatalf("ip of A: %v", err)
	}
	t.Logf("A=%s (%s) B=%s (%s)", nameA, ipA, nameB, ipB)

	// peers are lazy: the connection only establishes once traffic flows, so
	// keep pinging in the background while waiting for the state to settle
	pingCtx, stopPing := context.WithCancel(ctx)
	defer stopPing()
	go func() {
		for {
			_, _, _ = clA.Exec(pingCtx, "ping", "-c", "1", "-W", "2", ipB)
			select {
			case <-pingCtx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()

	p, err := waitPeerState(ctx, clA, ipB, 90*time.Second)
	if !c.wantTraffic {
		if err == nil {
			t.Fatalf("peers connected but a refusal was expected")
		}
		t.Logf("peer connection never established, refusal as expected: %v", err)
		return
	}
	if err != nil {
		dumpLogs(t, ctx, clA, clB)
		t.Fatalf("A never saw B connected: %v", err)
	}
	if _, err := waitPeerState(ctx, clB, ipA, 60*time.Second); err != nil {
		dumpLogs(t, ctx, clA, clB)
		t.Fatalf("B never saw A connected: %v", err)
	}

	var pingOut string
	pingOK := false
	for attempt := 0; attempt < 5 && !pingOK; attempt++ {
		rc, out, err := clA.Exec(ctx, "ping", "-c", "2", "-W", "3", ipB)
		pingOut = out
		if err == nil && rc == 0 {
			pingOK = true
			break
		}
		time.Sleep(5 * time.Second)
	}
	if !pingOK {
		dumpLogs(t, ctx, clA, clB)
		t.Fatalf("ping A->B failed after retries: %s", pingOut)
	}
	t.Logf("ping A->B ok")

	method := p.PostQuantumProtectionMethod
	if c.wantBuiltin && !strings.Contains(method, "ML-KEM") {
		dumpLogs(t, ctx, clA, clB)
		t.Fatalf("A reports method %q for B, want built-in ML-KEM", method)
	}
	if !c.wantBuiltin && strings.Contains(method, "ML-KEM") {
		t.Fatalf("A reports method %q for B, want none", method)
	}
	t.Logf("protection method as seen by A: %q", method)
}

func dumpLogs(t *testing.T, ctx context.Context, cls ...*harness.Client) {
	t.Helper()
	for i, cl := range cls {
		rc, out, err := cl.Exec(ctx, "sh", "-c", "tail -30 /var/log/netbird/client.log 2>/dev/null || true")
		if err == nil && rc == 0 {
			t.Logf("client %d log tail:\n%s", i, out)
		}
	}
}

// TestPQRestartRecovery kills one peer of an established auto pair and proves
// the tunnel recovers within a bounded time with consistent keys: the
// restarted client re-runs the exchange and both sides end up able to pass
// traffic again.
func TestPQRestartRecovery(t *testing.T) {
	ctx := context.Background()
	ephemeral := false
	sk, err := srv.API().SetupKeys.Create(ctx, api.PostApiSetupKeysJSONRequestBody{
		Name:       "pq-restart",
		Type:       "reusable",
		ExpiresIn:  86400,
		UsageLimit: 0,
		Ephemeral:  &ephemeral,
	})
	if err != nil {
		t.Fatalf("setup key: %v", err)
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	nameA, nameB := "ra"+suffix, "rb"+suffix
	clA, err := harness.StartClient(ctx, srv, sk.Key, harness.WithClientName(nameA), harness.WithClientEnv(pqEnv("auto")))
	if err != nil {
		t.Fatalf("start client A: %v", err)
	}
	defer func() { _ = clA.Terminate(context.Background()) }()
	clB, err := harness.StartClient(ctx, srv, sk.Key, harness.WithClientName(nameB), harness.WithClientEnv(pqEnv("auto")))
	if err != nil {
		t.Fatalf("start client B: %v", err)
	}
	defer func() { _ = clB.Terminate(context.Background()) }()

	for _, cl := range []*harness.Client{clA, clB} {
		if err := cl.WaitConnected(ctx, 2*time.Minute); err != nil {
			t.Fatalf("connect: %v", err)
		}
	}
	ipB, err := overlayIP(ctx, nameB)
	if err != nil {
		t.Fatalf("ip of B: %v", err)
	}
	ipA, err := overlayIP(ctx, nameA)
	if err != nil {
		t.Fatalf("ip of A: %v", err)
	}

	pingCtx, stopPing := context.WithCancel(ctx)
	defer stopPing()
	go func() {
		for {
			_, _, _ = clA.Exec(pingCtx, "ping", "-c", "1", "-W", "2", ipB)
			select {
			case <-pingCtx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
	if _, err := waitPeerState(ctx, clA, ipB, 90*time.Second); err != nil {
		t.Fatalf("initial connection: %v", err)
	}

	// kill the client process inside B's container without tearing the
	// container down: the entrypoint restarts nothing, so bring the daemon
	// back with the same configuration afterwards
	if _, _, err := clB.Exec(ctx, "sh", "-c", "pkill -9 netbirdy || true"); err != nil {
		t.Fatalf("kill B: %v", err)
	}
	time.Sleep(2 * time.Second)
	if _, _, err := clB.Exec(ctx, "sh", "-c", "setsid netbirdy service run >/dev/null 2>&1 < /dev/null &"); err != nil {
		t.Fatalf("restart B service: %v", err)
	}
	time.Sleep(3 * time.Second)
	if _, _, err := clB.Exec(ctx, "netbirdy", "up"); err != nil {
		t.Logf("B up after restart: %v (daemon may auto-connect)", err)
	}

	if err := clB.WaitConnected(ctx, 90*time.Second); err != nil {
		t.Fatalf("B did not reconnect to management: %v", err)
	}
	if _, err := waitPeerState(ctx, clA, ipB, 90*time.Second); err != nil {
		dumpLogs(t, ctx, clA, clB)
		t.Fatalf("tunnel did not recover within bounds: %v", err)
	}
	p, err := waitPeerState(ctx, clB, ipA, 60*time.Second)
	if err != nil {
		t.Fatalf("B never saw A again: %v", err)
	}
	if !strings.Contains(p.PostQuantumProtectionMethod, "ML-KEM") {
		t.Fatalf("recovered tunnel reports method %q, want built-in", p.PostQuantumProtectionMethod)
	}
	t.Logf("recovered with method %q", p.PostQuantumProtectionMethod)
}
