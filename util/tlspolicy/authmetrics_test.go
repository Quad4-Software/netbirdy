package tlspolicy

import (
	"errors"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAuthResultClassification drives optional-mode handshakes through a real
// listener and checks each lands in its outcome class.
func TestAuthResultClassification(t *testing.T) {
	dir := t.TempDir()
	ca := newTestCA(t, dir, "ca")
	f := newPeerAuthFixture(t)
	validCert := peerAuthCert(t, f)

	var mu sync.Mutex
	results := map[AuthResult]int{}
	report := func(r AuthResult) {
		mu.Lock()
		results[r]++
		mu.Unlock()
	}

	opts := ClientCertOptions{Mode: ClientCertPeerAuthOptional, PeerAuthKeys: f.keys, OnAuthResult: report}
	addr, pool := startPeerAuthServer(t, ca, opts)

	_, err := dialWithClientCert(t, addr, pool, nil)
	require.NoError(t, err)
	_, err = dialWithClientCert(t, addr, pool, validCert)
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 1, results[AuthResultNoCertificate], "the certless handshake must be counted")
	require.Equal(t, 1, results[AuthResultCertificateValid], "the valid certificate must be counted")
	require.Zero(t, results[AuthResultCertificateInvalid])
}

func TestReportAuthResultsModeSelection(t *testing.T) {
	// Enforcing modes skip the migration reminder; the selection itself is
	// the behavior, the counter construction is covered above.
	require.NotNil(t, ReportAuthResults(ClientCertPeerAuthOptional, noopMeter(), "test", "flag"))
	require.NotNil(t, ReportAuthResults(ClientCertPeerAuth, noopMeter(), "test", "flag"))
}

func TestClassifyVerifyOutcome(t *testing.T) {
	require.Equal(t, AuthResultCertificateValid, classifyVerifyOutcome(nil))
	require.Equal(t, AuthResultCertificateInvalid, classifyVerifyOutcome(errTest))
}

var errTest = errors.New("test")

func noopMeter() metric.Meter {
	return noop.NewMeterProvider().Meter("")
}
