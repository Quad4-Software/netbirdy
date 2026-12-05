package tlspolicy

import (
	"crypto/tls"
	"reflect"
	"testing"
)

// TestProfilesAreDeterministicAndIdempotent is metamorphic: building the
// same profile twice yields identical configuration, and applying a profile
// on top of a configured config changes nothing the second time.
func TestProfilesAreDeterministicAndIdempotent(t *testing.T) {
	for _, profile := range []Profile{ProfileModern, ProfileStrict} {
		build := func() *tls.Config {
			cfg := &tls.Config{}
			if err := ApplyServer(cfg, tls.VersionTLS13, profile); err != nil {
				t.Fatalf("%s: %v", profile, err)
			}
			return cfg
		}
		first := build()
		second := build()
		if first.MinVersion != second.MinVersion || !reflect.DeepEqual(first.CurvePreferences, second.CurvePreferences) || !reflect.DeepEqual(first.CipherSuites, second.CipherSuites) {
			t.Fatalf("%s profile is not deterministic", profile)
		}
		beforeMin := first.MinVersion
		beforeCurves := append([]tls.CurveID(nil), first.CurvePreferences...)
		beforeCiphers := append([]uint16(nil), first.CipherSuites...)
		if err := ApplyServer(first, tls.VersionTLS13, profile); err != nil {
			t.Fatalf("%s reapply: %v", profile, err)
		}
		if beforeMin != first.MinVersion || !reflect.DeepEqual(beforeCurves, first.CurvePreferences) || !reflect.DeepEqual(beforeCiphers, first.CipherSuites) {
			t.Fatalf("%s profile is not idempotent", profile)
		}
	}
}
