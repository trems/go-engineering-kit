package version

import (
	"bytes"
	"encoding/json"
	"runtime/debug"
	"strings"
	"testing"
)

func TestRenderText(t *testing.T) {
	info := Current()
	out, err := Render("text")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{
		"gek " + info.Version,
		"commit " + info.Commit,
		"supported: go " + SupportedGo,
		"golangci-lint " + SupportedGolangciLint,
		"archcheck " + info.Version,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderEmptyFormatIsText(t *testing.T) {
	empty, err := Render("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	text, err := Render("text")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if empty != text {
		t.Errorf("empty format = %q, want same as text %q", empty, text)
	}
}

func TestRenderJSONShape(t *testing.T) {
	out, err := Render("json")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	for _, key := range []string{"version", "commit", "date", "go_version", "os", "arch", "supported"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("json missing key %q:\n%s", key, out)
		}
	}
	supported, ok := raw["supported"].(map[string]any)
	if !ok {
		t.Fatalf("supported is not an object:\n%s", out)
	}
	for _, key := range []string{"go", "golangci_lint", "archcheck"} {
		if _, ok := supported[key]; !ok {
			t.Errorf("supported missing key %q:\n%s", key, out)
		}
	}
}

func TestRenderUnknownFormat(t *testing.T) {
	if _, err := Render("yaml"); err == nil {
		t.Fatal("expected error for unknown format")
	}
}

func TestCurrentPopulated(t *testing.T) {
	info := Current()
	if info.Version == "" || info.Commit == "" || info.Date == "" {
		t.Errorf("metadata not populated: %+v", info)
	}
	if info.GoVersion == "" || info.OS == "" || info.Arch == "" {
		t.Errorf("runtime info not populated: %+v", info)
	}
	if info.Supported.Go != SupportedGo ||
		info.Supported.GolangciLint != SupportedGolangciLint ||
		info.Supported.Archcheck != info.Version {
		t.Errorf("supported matrix mismatch: %+v", info.Supported)
	}
}

func TestArchcheckBanner(t *testing.T) {
	info := Current()
	got := ArchcheckBanner()
	wantPrefix := "archcheck " + info.Version + " (commit " + info.Commit + ", built " + info.Date + ", "
	if !strings.HasPrefix(got, wantPrefix) || !strings.HasSuffix(got, ")") {
		t.Fatalf("ArchcheckBanner() = %q, want prefix %q and trailing ')'", got, wantPrefix)
	}
	if strings.Contains(got, " go go") {
		t.Fatalf("ArchcheckBanner() contains redundant 'go go': %q", got)
	}
}

func TestResolveMetadata(t *testing.T) {
	biTagged := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.6.0"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "1234567890abcdef"},
			{Key: "vcs.time", Value: "2026-12-29T00:00:00Z"},
			{Key: "vcs.modified", Value: "false"},
		},
	}
	biDirty := &debug.BuildInfo{
		Main: debug.Module{Version: "(devel)"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "deadbeef"},
			{Key: "vcs.time", Value: "2026-12-29T12:00:00Z"},
			{Key: "vcs.modified", Value: "true"},
		},
	}

	cases := []struct {
		name                          string
		ver, commit, date             string
		bi                            *debug.BuildInfo
		wantVer, wantCommit, wantDate string
	}{
		{
			name:       "nil build info preserves defaults",
			ver:        defaultVersion,
			commit:     defaultCommit,
			date:       defaultDate,
			bi:         nil,
			wantVer:    defaultVersion,
			wantCommit: defaultCommit,
			wantDate:   defaultDate,
		},
		{
			name:       "go install tagged version and vcs settings",
			ver:        defaultVersion,
			commit:     defaultCommit,
			date:       defaultDate,
			bi:         biTagged,
			wantVer:    "v0.6.0",
			wantCommit: "1234567890abcdef",
			wantDate:   "2026-12-29T00:00:00Z",
		},
		{
			name:       "devel build keeps default version and marks dirty commit",
			ver:        defaultVersion,
			commit:     defaultCommit,
			date:       defaultDate,
			bi:         biDirty,
			wantVer:    defaultVersion,
			wantCommit: "deadbeef-dirty",
			wantDate:   "2026-12-29T12:00:00Z",
		},
		{
			name:       "ldflags overrides take precedence over build info",
			ver:        "v0.6.0-rc1",
			commit:     "cafebabe",
			date:       "2026-01-01T00:00:00Z",
			bi:         biTagged,
			wantVer:    "v0.6.0-rc1",
			wantCommit: "cafebabe",
			wantDate:   "2026-01-01T00:00:00Z",
		},
		{
			name:       "partial ldflags override fills unset fields from build info",
			ver:        "v0.6.0-custom",
			commit:     defaultCommit,
			date:       defaultDate,
			bi:         biTagged,
			wantVer:    "v0.6.0-custom",
			wantCommit: "1234567890abcdef",
			wantDate:   "2026-12-29T00:00:00Z",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotVer, gotCommit, gotDate := resolveMetadata(tc.ver, tc.commit, tc.date, tc.bi)
			if gotVer != tc.wantVer || gotCommit != tc.wantCommit || gotDate != tc.wantDate {
				t.Fatalf("resolveMetadata = (%q, %q, %q), want (%q, %q, %q)",
					gotVer, gotCommit, gotDate, tc.wantVer, tc.wantCommit, tc.wantDate)
			}
		})
	}
}

func TestRunHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help", "-help", "--h"} {
		var stdout, stderr bytes.Buffer
		if code := Run([]string{arg}, &stdout, &stderr); code != 0 {
			t.Fatalf("Run(%q) = %d, want 0", arg, code)
		}
		if stdout.Len() != 0 {
			t.Errorf("Run(%q) wrote stdout: %q", arg, stdout.String())
		}
		if !strings.Contains(stderr.String(), "Usage: gek version [-format=text|json]") {
			t.Errorf("Run(%q) stderr missing usage: %q", arg, stderr.String())
		}
	}
}

func TestRun(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"no args", nil, 0, "gek ", ""},
		{"text", []string{"-format=text"}, 0, "gek ", ""},
		{"json", []string{"-format=json"}, 0, "{", ""},
		{"double dash json", []string{"--format", "json"}, 0, "{", ""},
		{"unknown format", []string{"-format=xml"}, 2, "", "unknown format"},
		{"missing value", []string{"-format"}, 2, "", "-format requires a value"},
		{"unknown arg", []string{"extra"}, 2, "", "unknown argument"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run(tc.args, &stdout, &stderr)
			if code != tc.wantCode {
				t.Fatalf("exit = %d, want %d\nstdout:\n%s\nstderr:\n%s", code, tc.wantCode, stdout.String(), stderr.String())
			}
			if tc.wantStdout != "" && !strings.Contains(stdout.String(), tc.wantStdout) {
				t.Errorf("stdout missing %q:\n%s", tc.wantStdout, stdout.String())
			}
			if tc.wantStderr != "" && !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("stderr missing %q:\n%s", tc.wantStderr, stderr.String())
			}
		})
	}
}
