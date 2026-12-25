package severity

import "testing"

func TestPassThroughSeverityDefaultsAndOverrides(t *testing.T) {
	dir := t.TempDir()

	// Omitted passthrough: ARCH005 stays unset so archcheck tag / default applies.
	omitted := writeFile(t, dir, "omitted.yaml", "version: 1\n")
	eng, err := New(omitted, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := eng.Lookup("ARCH005"); ok {
		t.Fatalf("expected ARCH005 unset when passthrough omitted")
	}
	if got, _ := eng.Classify("ARCH005", "ARCH005", "audit"); got != Audit {
		t.Fatalf("omitted + tagged audit = %q, want audit", got)
	}

	// Enabled without explicit severity defaults to audit (experimental).
	enabled := writeFile(t, dir, "enabled.yaml", "version: 1\npassthrough:\n  enabled: true\n")
	eng, err = New(enabled, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := eng.Lookup("ARCH005"); !ok || got != Audit {
		t.Fatalf("passthrough enabled default = (%q, %v), want (audit, true)", got, ok)
	}

	// Explicit blocking overrides default audit.
	blocking := writeFile(t, dir, "blocking.yaml", "version: 1\npassthrough:\n  enabled: true\n  severity: blocking\n")
	eng, err = New(blocking, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := eng.Classify("ARCH005", "ARCH005", "audit"); got != Blocking {
		t.Fatalf("explicit blocking = %q, want blocking", got)
	}

	// CLI override beats archcheck.yaml.
	eng, err = New(enabled, "", []string{"ARCH005=advisory"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := eng.Classify("ARCH005", "ARCH005", "audit"); got != Advisory {
		t.Fatalf("CLI override = %q, want advisory", got)
	}

	// Disabled maps to off.
	disabled := writeFile(t, dir, "disabled.yaml", "version: 1\npassthrough:\n  enabled: false\n")
	eng, err = New(disabled, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := eng.Lookup("ARCH005"); !ok || got != Off {
		t.Fatalf("disabled = (%q, %v), want (off, true)", got, ok)
	}

	// Disabled with non-off severity is a config error.
	bad := writeFile(t, dir, "bad.yaml", "version: 1\npassthrough:\n  enabled: false\n  severity: audit\n")
	if _, err := New(bad, "", nil); err == nil {
		t.Fatalf("expected error for disabled passthrough with severity: audit")
	}

	// ARCH001-ARCH003 still default to blocking when enabled without severity.
	legacy := writeFile(t, dir, "legacy.yaml", "version: 1\nctorbypass:\n  enabled: true\n")
	eng, err = New(legacy, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := eng.Classify("ARCH001", "ARCH001", ""); got != Blocking {
		t.Fatalf("ARCH001 default = %q, want blocking", got)
	}
}
