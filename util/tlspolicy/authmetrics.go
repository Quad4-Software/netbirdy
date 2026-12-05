package tlspolicy

import (
	"context"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// NewAuthResultCounter builds the OnAuthResult callback counting handshakes
// by client certificate outcome. Operators watch the no_certificate series
// to learn when every client presents one and verification can be enforced.
// A meter that cannot create the counter degrades to no reporting rather
// than failing the listener.
func NewAuthResultCounter(meter metric.Meter, name string) func(AuthResult) {
	counter, err := meter.Int64Counter(name,
		metric.WithDescription("TLS handshakes by client certificate authentication result"),
	)
	if err != nil {
		log.Errorf("cannot create the client certificate auth result counter: %v", err)
		return nil
	}
	return func(result AuthResult) {
		counter.Add(context.Background(), 1, metric.WithAttributes(attribute.String("result", string(result))))
	}
}

// NewAuthResultReporter combines the outcome counter with the migration
// reminder for a listener that accepts unauthenticated clients: at most one
// warning per hour, emitted when a handshake without a certificate was seen,
// naming the flag that enforces verification. The reminder exists because
// the migration mode otherwise hides the legacy clients it is meant to
// count.
func NewAuthResultReporter(meter metric.Meter, name, enforceFlag string) func(AuthResult) {
	count := NewAuthResultCounter(meter, name)
	var mu sync.Mutex
	lastWarn := time.Time{}

	return func(result AuthResult) {
		if count != nil {
			count(result)
		}
		if result != AuthResultNoCertificate {
			return
		}
		mu.Lock()
		if time.Since(lastWarn) < time.Hour {
			mu.Unlock()
			return
		}
		lastWarn = time.Now()
		mu.Unlock()
		log.Warnf("clients are still connecting without a certificate; enforce verification with %s when no legacy clients remain", enforceFlag)
	}
}

// ReportAuthResults builds the handshake outcome callback for a server: the
// counter always, plus the hourly migration reminder while the mode accepts
// unauthenticated clients, because an enforcing mode has nothing to migrate.
func ReportAuthResults(mode ClientCertMode, meter metric.Meter, name, enforceFlag string) func(AuthResult) {
	switch mode {
	case ClientCertPeerAuthOptional, ClientCertRequest:
		return NewAuthResultReporter(meter, name, enforceFlag)
	default:
		return NewAuthResultCounter(meter, name)
	}
}
