package config

import "testing"

// Lazurio fork: version-updaters is off unless set, in the legacy flat layout
// (as Machines renders config.json) and in the v8 layout under requests.
func TestLazurioVersionUpdatersConfig(t *testing.T) {
	for name, tc := range map[string]struct {
		src  string
		want bool
	}{
		"legacy default": {`{"port": 8317}`, false},
		"legacy on":      {`{"port": 8317, "version-updaters": true}`, true},
		"v8 default":     {"config-version: 8\nrequests:\n  proxy-url: \"\"\n", false},
		"v8 on":          {"config-version: 8\nrequests:\n  version-updaters: true\n", true},
	} {
		cfg, err := ParseConfigBytes([]byte(tc.src))
		if err != nil {
			t.Fatalf("%s: ParseConfigBytes: %v", name, err)
		}
		if cfg.VersionUpdaters != tc.want {
			t.Fatalf("%s: VersionUpdaters = %v, want %v", name, cfg.VersionUpdaters, tc.want)
		}
	}
}
