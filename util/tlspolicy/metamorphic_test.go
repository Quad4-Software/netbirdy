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
		before := *first
		if err := ApplyServer(first, tls.VersionTLS13, profile); err != nil {
			t.Fatalf("%s reapply: %v", profile, err)
		}
		if before.MinVersion != first.MinVersion || !reflect.DeepEqual(before.CurvePreferences, first.CurvePreferences) || !reflect.DeepEqual(before.CipherSuites, first.CipherSuites) {
			t.Fatalf("%s profile is not idempotent", profile)
		}
	}
}
