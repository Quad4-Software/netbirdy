package profilemanager

import (
	"encoding/json"
	"testing"
)

// FuzzConfigFromJSON feeds hostile JSON to the config loader. It must never
// panic, and a config that loads must survive a second round trip.
func FuzzConfigFromJSON(f *testing.F) {
	for _, seed := range []string{
		`{}`, `{"WgIface":"wg0"}`, `{"MTU":1420}`, `null`, `[]`, `{"MTU":"abc"}`,
		`{"MTU":-1}`, `{"MTU":1e100}`, `{"PreSharedKey":"AAAA"}`,
		`{"DNSConfig":{"CustomInterface":true}}`, ``, `{"MTU":1420`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, jsonStr string) {
		cfg, err := ConfigFromJSON(jsonStr)
		if err != nil {
			return
		}
		if cfg == nil {
			t.Fatal("nil config without error")
		}
		out, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("loaded config does not marshal: %v", err)
		}
		if _, err := ConfigFromJSON(string(out)); err != nil {
			t.Fatalf("round trip of a loaded config failed: %v", err)
		}
	})
}
