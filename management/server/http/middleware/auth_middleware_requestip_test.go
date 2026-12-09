package middleware

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestIP_UnmapsV4MappedAddress(t *testing.T) {
	r, err := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	require.NoError(t, err)
	r.RemoteAddr = "[::ffff:203.0.113.9]:4242"

	ip, ok := requestIP(r)
	require.True(t, ok)
	assert.Equal(t, "203.0.113.9", ip.String())
}
