package cli_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/cli"
)

func TestMutateCLIFlagsAndHelp(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := cli.Run([]string{"mutate", "--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("mutate --help code=%d stderr=%s", code, errBuf.String())
	}
	help := errBuf.String() + out.String()
	for _, flag := range []string{"--base", "--dir", "--tags", "--multi-module", "--all", "--format", "--min-efficacy", "--gremlins-bin", "--timeout"} {
		if !strings.Contains(help, flag) {
			t.Fatalf("mutate --help missing %s:\n%s", flag, help)
		}
	}

	// Reject explicit --all combined with --base.
	out.Reset()
	errBuf.Reset()
	if code := cli.Run([]string{"mutate", "--all", "--base", "HEAD"}, &out, &errBuf); code != 2 {
		t.Fatalf("mutate --all --base: code=%d, want 2", code)
	}

	// Reject invalid --min-efficacy.
	out.Reset()
	errBuf.Reset()
	if code := cli.Run([]string{"mutate", "--min-efficacy", "150"}, &out, &errBuf); code != 2 {
		t.Fatalf("mutate --min-efficacy 150: code=%d, want 2", code)
	}

	// Reject non-positive --timeout.
	out.Reset()
	errBuf.Reset()
	if code := cli.Run([]string{"mutate", "--timeout", "0s"}, &out, &errBuf); code != 2 {
		t.Fatalf("mutate --timeout 0s: code=%d, want 2", code)
	}

	// Top-level help mentions mutate.
	out.Reset()
	errBuf.Reset()
	if code := cli.Run([]string{"--help"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "mutate") {
		t.Fatalf("top help missing mutate: code=%d out=%s", code, out.String())
	}
}
