package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	kitassets "github.com/trems/go-engineering-kit"
	"github.com/trems/go-engineering-kit/kit/internal/projectcfg"
	"github.com/trems/go-engineering-kit/kit/internal/version"
)

const (
	versionProbeTimeout = 5 * time.Second
	maxVersionLen       = 256
)

// auditEvidence collects per-module config digests and the resolved archcheck
// invocation during an audit run.
type auditEvidence struct {
	configDigests map[string]string
	archInv       ArchcheckInvocation
}

type policyDigestInput struct {
	Profile              string   `json:"profile"`
	MultiModule          string   `json:"multi_module"`
	Tags                 []string `json:"tags"`
	FailOnAdvisory       bool     `json:"fail_on_advisory"`
	FailOnGate           bool     `json:"fail_on_gate"`
	SeverityConfigHash   string   `json:"severity_config_sha256"`
	RuleSeverity         []string `json:"rule_severity"`
	ProjectConfigPresent bool     `json:"project_config_present"`
	ProjectConfigSHA256  string   `json:"project_config_sha256,omitempty"`
	CleanPackages        []string `json:"clean_packages,omitempty"`
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// configDigest returns the lowercase SHA-256 hex digest of an effective config
// file (or embedded profile sentinel). Unreadable configs fail closed.
func configDigest(cfg string) (string, error) {
	if profile, isEmbedded := strings.CutPrefix(cfg, embeddedConfigPrefix); isEmbedded {
		data, err := kitassets.ProfileConfig(profile)
		if err != nil {
			return "", fmt.Errorf("config digest %s: %w", cfg, err)
		}
		return sha256Hex(data), nil
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		return "", fmt.Errorf("config digest %s: %w", cfg, err)
	}
	return sha256Hex(data), nil
}

// policyDigest returns a deterministic SHA-256 hex digest over the effective
// policy inputs. Unreadable severity config files fail closed.
func policyDigest(opts Options, tags []string) (string, error) {
	return policyDigestWithProject(opts, tags, projectcfg.Result{})
}

// policyDigestWithProject is policyDigest plus the resolved project config
// contribution (presence, raw SHA-256, resolved fail_on_gate, clean_packages).
func policyDigestWithProject(opts Options, tags []string, pc projectcfg.Result) (string, error) {
	var sevHash string
	if opts.SeverityConfig != "" {
		data, err := os.ReadFile(opts.SeverityConfig)
		if err != nil {
			return "", fmt.Errorf("severity config digest %s: %w", opts.SeverityConfig, err)
		}
		sevHash = sha256Hex(data)
	}
	rules := make([]string, len(opts.RuleSeverity))
	copy(rules, opts.RuleSeverity)
	sort.Strings(rules)

	payload, err := json.Marshal(policyDigestInput{
		Profile:              opts.Profile,
		MultiModule:          opts.MultiModule,
		Tags:                 sortedUnique(tags),
		FailOnAdvisory:       opts.FailOnAdvisory,
		FailOnGate:           pc.FailOnGate,
		SeverityConfigHash:   sevHash,
		RuleSeverity:         rules,
		ProjectConfigPresent: pc.Present,
		ProjectConfigSHA256:  pc.ConfigSHA256,
		CleanPackages:        sortedUnique(pc.CleanPackages),
	})
	if err != nil {
		return "", fmt.Errorf("policy digest marshal: %w", err)
	}
	return sha256Hex(payload), nil
}

func sortedUnique(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	cp := make([]string, len(in))
	copy(cp, in)
	sort.Strings(cp)
	out := make([]string, 0, len(cp))
	for _, s := range cp {
		if len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}

// probeAuditVersions attaches probed golangci-lint and archcheck version
// strings to versions when the output format benefits from comparability evidence.
func probeAuditVersions(ctx context.Context, p *prepared, versions map[string]string, stats toolStats, archInv ArchcheckInvocation) {
	if !shouldProbeVersions(p.format) {
		return
	}
	if stats.golangci.Ran {
		if v := probeToolVersion(ctx, p, "golangci-lint", "--version"); v != "" {
			versions["golangci-lint"] = v
		}
	}
	if stats.arch.Ran {
		if archInv.Source == "built-in" {
			versions["archcheck"] = version.ArchcheckBanner()
		} else if archInv.Bin != "" {
			if v := probeToolVersion(ctx, p, archInv.Bin, "-version"); v != "" {
				versions["archcheck"] = v
			}
		}
	}
}

// shouldProbeVersions limits version subprocess probes to machine-readable
// formats so text/markdown runs avoid extra exec calls.
func shouldProbeVersions(format string) bool {
	switch format {
	case "json", "gitlab", "sarif", "summary":
		return true
	default:
		return false
	}
}

// probeToolVersion runs a version command via p.exec and returns its first
// non-empty trimmed stdout line (bounded to maxVersionLen bytes). Any error,
// non-zero exit, or timeout returns "" so missing probes never alter gate results.
func probeToolVersion(ctx context.Context, p *prepared, bin string, args ...string) string {
	if bin == "" || ctx.Err() != nil {
		return ""
	}
	probeCtx, cancel := context.WithTimeout(ctx, versionProbeTimeout)
	defer cancel()
	res := p.exec.Run(probeCtx, p.root, p.baseEnv(), bin, args...)
	if res.Err != nil || res.ExitCode != 0 {
		return ""
	}
	return firstTrimmedLine(string(res.Stdout), maxVersionLen)
}

func firstTrimmedLine(s string, maxLen int) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > maxLen {
			return strings.TrimSpace(line[:maxLen])
		}
		return line
	}
	return ""
}
