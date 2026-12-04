package ws

import (
	"crypto/tls"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClientTLSConfigUsesHybridPreference(t *testing.T) {
	config := clientTLSConfig(nil, "relay.example.com")
	assert.Equal(t, tls.X25519MLKEM768, config.CurvePreferences[0])
	assert.Equal(t, "relay.example.com", config.ServerName)
	assert.Zero(t, config.MinVersion, "client TLS versions stay at the Go default")
}
