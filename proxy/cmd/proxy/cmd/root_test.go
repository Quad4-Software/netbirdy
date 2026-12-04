package cmd

import (
	"crypto/tls"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/netbirdio/netbird/util/tlspolicy"
)

func TestParseMinTLSVersion(t *testing.T) {
	tests := []struct {
		value string
		want  uint16
	}{
		{value: "1.2", want: tls.VersionTLS12},
		{value: "1.3", want: tls.VersionTLS13},
	}

	for _, tc := range tests {
		t.Run(tc.value, func(t *testing.T) {
			got, err := tlspolicy.ParseMinVersion(tc.value)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestParseMinTLSVersionRejectsInvalidValues(t *testing.T) {
	for _, value := range []string{"", "1.1", "tls1.3", "2"} {
		t.Run(value, func(t *testing.T) {
			_, err := tlspolicy.ParseMinVersion(value)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "minimum TLS version")
		})
	}
}

func TestTLSFlagsRegistered(t *testing.T) {
	flag := rootCmd.Flags().Lookup("min-tls-version")
	require.NotNil(t, flag)
	assert.Equal(t, "1.3", flag.DefValue)
	flag = rootCmd.Flags().Lookup("tls-profile")
	require.NotNil(t, flag)
	assert.Equal(t, "modern", flag.DefValue)
}

func TestParseTLSProfile(t *testing.T) {
	profile, err := tlspolicy.ParseProfile("strict")
	require.NoError(t, err)
	assert.Equal(t, tlspolicy.ProfileStrict, profile)
	_, err = tlspolicy.ParseProfile("legacy")
	require.Error(t, err)
}
