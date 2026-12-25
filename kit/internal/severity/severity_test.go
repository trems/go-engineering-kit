package severity

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseLevel(t *testing.T) {
	for in, want := range map[string]Level{
		"blocking": Blocking, "Advisory": Advisory, " audit ": Audit, "off": Off,
	} {
		got, err := ParseLevel(in)
		if err != nil || got != want {
			t.Fatalf("ParseLevel(%q)=%q,%v want %q", in, got, err, want)
		}
	}
	if _, err := ParseLevel("fatal"); err == nil {
		t.Fatal("expected error for invalid level")
	}
}

func TestLayeringAndClassify(t *testing.T) {
	dir := t.TempDir()
	arch := writeFile(t, dir, "archcheck.yaml", `version: 1
ctorbypass:
  enabled: true
  severity: advisory
crossconv:
  enabled: false
domainfields:
  enabled: true
boundaries:
  - name: no-infra
    severity: audit
  - name: no-service
`)
	sev := writeFile(t, dir, "sev.yaml", `version: 1
rules:
  ARCH001: audit
  errcheck: advisory
  ARCH004:no-service: audit
`)
	eng, err := New(arch, sev, []string{"errcheck=blocking", "ARCH002=blocking", "ARCH004:no-infra=off"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		rule, tagged string
		want         Level
	}{
		{"ARCH001", "", Audit},            // severity-config overrides archcheck
		{"ARCH002", "", Blocking},         // CLI overrides enabled:false
		{"ARCH003", "", Blocking},         // default blocking
		{"ARCH004:no-infra", "", Off},     // CLI overrides specific boundary
		{"ARCH004:no-service", "", Audit}, // severity-config specific boundary
		{"ARCH004", "", Blocking},         // plain ARCH004 not overwritten by boundaries
		{"errcheck", "", Blocking},        // CLI overrides severity-config
		{"revive", "advisory", Advisory},  // tag used when no explicit config
		{"staticcheck", "audit", Audit},   // tag used
		{"unused", "", Blocking},          // fallback blocking
	}
	for _, tc := range cases {
		got, _ := eng.Classify(tc.rule, BaseRule(tc.rule), tc.tagged)
		if got != tc.want {
			t.Errorf("Classify(%q, tagged=%q)=%q want %q", tc.rule, tc.tagged, got, tc.want)
		}
	}
}

func TestBoundarySeveritiesDoNotSetPlainARCH004(t *testing.T) {
	dir := t.TempDir()
	arch := writeFile(t, dir, "archcheck.yaml", `version: 1
boundaries:
  - name: a
    severity: audit
  - name: b
    severity: advisory
`)
	eng, err := New(arch, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := eng.Classify("ARCH004:a", "ARCH004", ""); got != Audit {
		t.Fatalf("boundary a = %q want audit", got)
	}
	if got, _ := eng.Classify("ARCH004:b", "ARCH004", ""); got != Advisory {
		t.Fatalf("boundary b = %q want advisory", got)
	}
	if got, _ := eng.Classify("ARCH004", "ARCH004", ""); got != Blocking {
		t.Fatalf("plain ARCH004 = %q want blocking", got)
	}
}

func TestTagOverriddenByExplicitConfig(t *testing.T) {
	eng, err := New("", "", []string{"ARCH001=blocking"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := eng.Classify("ARCH001", "ARCH001", "advisory")
	if got != Blocking {
		t.Fatalf("explicit override must win over tag, got %q", got)
	}
}

func TestArchcheckSeverityValidation(t *testing.T) {
	dir := t.TempDir()
	bad := writeFile(t, dir, "bad.yaml", "version: 1\nctorbypass:\n  enabled: true\n  severity: bogus\n")
	if _, err := New(bad, "", nil); err == nil {
		t.Fatal("invalid severity should fail")
	}
	conflict := writeFile(t, dir, "conflict.yaml", "version: 1\ncrossconv:\n  enabled: false\n  severity: blocking\n")
	if _, err := New(conflict, "", nil); err == nil {
		t.Fatal("enabled:false with non-off severity should fail")
	}
	ok := writeFile(t, dir, "ok.yaml", "version: 1\ncrossconv:\n  enabled: false\n  severity: off\n")
	if _, err := New(ok, "", nil); err != nil {
		t.Fatalf("enabled:false+severity:off should pass: %v", err)
	}
}

func TestSeverityConfigValidation(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"unknown-key": "version: 1\nrules:\n  errcheck: advisory\nextra: true\n",
		"bad-level":   "version: 1\nrules:\n  errcheck: nope\n",
		"bad-version": "version: 2\nrules:\n  errcheck: advisory\n",
		"no-rules":    "version: 1\n",
	}
	for name, content := range cases {
		p := writeFile(t, dir, name+".yaml", content)
		if _, err := New("", p, nil); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if _, err := New("", "", []string{"bad"}); err == nil {
		t.Fatal("malformed override should fail")
	}
	if _, err := New("", "", []string{"errcheck=wat"}); err == nil {
		t.Fatal("invalid override level should fail")
	}
}
