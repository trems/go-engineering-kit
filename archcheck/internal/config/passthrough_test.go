package config

import "testing"

func TestPassThroughConfigDefaultsAndValidation(t *testing.T) {
	// Omitted passthrough stays disabled (SeverityOff) for backward compatibility.
	cfg, err := Parse([]byte("version: 1\n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.PassThrough.Enabled {
		t.Fatalf("expected PassThrough.Enabled=false when omitted")
	}
	if got := cfg.PassThrough.EffectiveSeverity(); got != SeverityOff {
		t.Fatalf("EffectiveSeverity() = %q, want off", got)
	}

	// Enabled without explicit severity defaults to audit (experimental).
	cfg, err = Parse([]byte("version: 1\npassthrough:\n  enabled: true\n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := cfg.PassThrough.EffectiveSeverity(); got != SeverityAudit {
		t.Fatalf("EffectiveSeverity() = %q, want audit", got)
	}

	// Explicit advisory / blocking / off.
	for _, tc := range []struct {
		sev  string
		want Severity
	}{
		{"advisory", SeverityAdvisory},
		{"blocking", SeverityBlocking},
		{"audit", SeverityAudit},
		{"off", SeverityOff},
	} {
		raw := "version: 1\npassthrough:\n  enabled: true\n  severity: " + tc.sev + "\n"
		cfg, err = Parse([]byte(raw))
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.sev, err)
		}
		if got := cfg.PassThrough.EffectiveSeverity(); got != tc.want {
			t.Fatalf("%s: EffectiveSeverity() = %q, want %q", tc.sev, got, tc.want)
		}
	}

	// Disabled with non-off severity must fail validation.
	for _, sev := range []string{"blocking", "advisory", "audit"} {
		raw := "version: 1\npassthrough:\n  enabled: false\n  severity: " + sev + "\n"
		if _, err := Parse([]byte(raw)); err == nil {
			t.Fatalf("expected error for enabled:false with severity:%s", sev)
		}
	}

	// Disabled with severity: off is valid.
	if _, err := Parse([]byte("version: 1\npassthrough:\n  enabled: false\n  severity: off\n")); err != nil {
		t.Fatalf("disabled with off should succeed: %v", err)
	}

	// Invalid glob pattern in allow_in_paths / ignore_funcs must fail validation.
	if _, err := Parse([]byte("version: 1\npassthrough:\n  enabled: true\n  allow_in_paths: [\"[bad\"]\n")); err == nil {
		t.Fatalf("expected error for invalid allow_in_paths glob")
	}
	if _, err := Parse([]byte("version: 1\npassthrough:\n  enabled: true\n  ignore_funcs: [\"[bad\"]\n")); err == nil {
		t.Fatalf("expected error for invalid ignore_funcs glob")
	}
}
