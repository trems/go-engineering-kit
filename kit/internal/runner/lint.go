package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	kitassets "github.com/trems/go-engineering-kit"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

// embeddedConfigPrefix marks a golangci config path as the profile embedded
// in the gek binary (no on-disk kit checkout); the suffix is the profile name.
const embeddedConfigPrefix = "embedded:"

// embeddedConfigPath returns the sentinel config path for an embedded
// profile.
func embeddedConfigPath(profile string) string {
	return embeddedConfigPrefix + profile
}

// EmbeddedProfileName reports the profile name behind an embedded sentinel
// config path (embeddedConfigPrefix + profile); ok is false for any other
// path, including plain on-disk configs.
func EmbeddedProfileName(config string) (profile string, ok bool) {
	return strings.CutPrefix(config, embeddedConfigPrefix)
}

type lintRun struct {
	findings []report.Finding
	exitCode int
	ran      bool
}

// rewriteProfilePaths switches a kit profile's relative-path-mode so
// path-based exclusions match repo/module-relative paths at the lint
// location instead of the repo's absolute location.
func (p *prepared) rewriteProfilePaths(content string) string {
	if p.gitRoot != "" {
		content = strings.ReplaceAll(content, "relative-path-mode: gomod", "relative-path-mode: gitroot")
		content = strings.ReplaceAll(content, "relative-path-mode: cfg", "relative-path-mode: gitroot")
		return content
	}
	// No git root: gomod keeps paths module-relative, so exclusions like
	// (^|/)(cmd|cli)(/|$) cannot match the repo's absolute location.
	return strings.ReplaceAll(content, "relative-path-mode: cfg", "relative-path-mode: gomod")
}

// diskProfileContent loads a kit profile config from disk under kitRoot
// (never a user's local .golangci.yml); handled is false when config is a
// plain on-disk config that must be passed through unrewritten.
func (p *prepared) diskProfileContent(config string) (content string, handled bool, err error) {
	if config == "" || p.kitRoot == "" {
		return "", false, nil
	}
	if filepath.Base(config) != ".golangci.yml" {
		return "", false, nil
	}
	profileDir := filepath.Dir(filepath.Dir(config))
	if filepath.Base(profileDir) != "profiles" ||
		filepath.Dir(profileDir) != filepath.Clean(p.kitRoot) {
		return "", false, nil
	}
	switch filepath.Base(filepath.Dir(config)) {
	case "minimal", "standard", "strict":
	default:
		return "", false, nil
	}
	data, err := os.ReadFile(config)
	if err != nil {
		return "", false, err
	}
	return string(data), true, nil
}

// tempProfileConfig copies a kit profile config into os.TempDir with its
// relative-path-mode rewritten (see rewriteProfilePaths), so path-based
// exclusions can never fire on a /cmd/ or /cli/ segment of the repo's
// absolute location. config is either a disk profile under kitRoot/profiles
// or the embedded-profile sentinel (embeddedConfigPrefix + profile). ok is
// false when config is a plain on-disk config that must be passed through
// unrewritten.
func (p *prepared) tempProfileConfig(config string) (tmpPath string, ok bool, err error) {
	var content string
	if profile, isEmbedded := strings.CutPrefix(config, embeddedConfigPrefix); isEmbedded {
		data, err := kitassets.ProfileConfig(profile)
		if err != nil {
			return "", false, err
		}
		content = string(data)
	} else {
		disk, handled, err := p.diskProfileContent(config)
		if err != nil || !handled {
			return "", handled, err
		}
		content = disk
	}
	content = p.rewriteProfilePaths(content)
	f, err := os.CreateTemp("", "kit-profile-*.golangci.yml")
	if err != nil {
		return "", false, fmt.Errorf("create temp kit profile config: %w", err)
	}
	tmpPath = f.Name()
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", false, fmt.Errorf("write temp kit profile config: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", false, fmt.Errorf("close temp kit profile config: %w", err)
	}
	return tmpPath, true, nil
}

func (p *prepared) runGolangci(m modules.Module, config, newFromRev string, wholeFiles bool) (lintRun, error) {
	if err := p.ctx.Err(); err != nil {
		return lintRun{}, err
	}
	tmp, err := os.CreateTemp("", "kit-golangci-*.json")
	if err != nil {
		return lintRun{}, fmt.Errorf("create golangci-lint JSON output file: %w", err)
	}
	jsonPath := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(jsonPath)
		return lintRun{}, fmt.Errorf("close golangci-lint JSON output file: %w", err)
	}
	defer func() { _ = os.Remove(jsonPath) }()
	// Kit profiles run from a temp copy with gitroot path mode so nested
	// modules keep their repo-relative path (cmd/sub/main.go keeps cmd/);
	// a user's local .golangci.yml is NEVER rewritten.
	cfg := config
	var extra []string
	if tmpCfg, ok, err := p.tempProfileConfig(config); err != nil {
		return lintRun{}, err
	} else if ok {
		defer func() { _ = os.Remove(tmpCfg) }()
		cfg = tmpCfg
		extra = []string{"--path-mode=abs"}
	}
	args := BuildGolangciArgs(cfg, p.opts.AllowParallelRunners, p.tags, newFromRev, wholeFiles, jsonPath)
	if len(extra) > 0 {
		// Insert extra flags before the trailing "./..." pattern.
		args = append(args[:len(args)-1], append(extra, args[len(args)-1:]...)...)
	}
	res := p.exec.Run(p.ctx, m.AbsDir, p.golangciEnv(), "golangci-lint", args...)
	if res.Err != nil {
		return lintRun{}, runError("golangci-lint", res, "")
	}
	if err := p.ctx.Err(); err != nil {
		return lintRun{}, err
	}
	switch res.ExitCode {
	case 0, 1:
	default:
		return lintRun{}, runError("golangci-lint", res, "")
	}
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		return lintRun{}, runError("golangci-lint", res, "JSON output missing")
	}
	findings, err := report.ParseGolangciJSONStrict(data, res.ExitCode)
	if err != nil {
		return lintRun{}, fmt.Errorf("golangci-lint: %w", err)
	}
	return lintRun{findings: findings, exitCode: res.ExitCode, ran: true}, nil
}

func (p *prepared) runArchcheck(m modules.Module, config string) (lintRun, error) {
	if err := p.ctx.Err(); err != nil {
		return lintRun{}, err
	}
	inv, err := p.resolveArchcheckInvocation()
	if err != nil {
		return lintRun{}, err
	}
	// archcheck -json exits 0 even with findings; non-zero is a package/config
	// error. It never uses the text-mode 0/1/3 contract. -min-severity=audit
	// overrides the caller's ARCHCHECK_MIN_SEVERITY so the policy layer (not
	// the environment) decides what fails.
	args := make([]string, 0, len(inv.Prefix)+5)
	args = append(args, inv.Prefix...)
	args = append(args, "-json", "-config", config, "-min-severity=audit", "./...")
	res := p.exec.Run(p.ctx, m.AbsDir, p.goflagsEnv(), inv.Bin, args...)
	if res.Err != nil {
		return lintRun{}, runError("archcheck", res, "")
	}
	if err := p.ctx.Err(); err != nil {
		return lintRun{}, err
	}
	if res.ExitCode != 0 {
		return lintRun{}, runError("archcheck", res, "package/config/load error")
	}
	findings, err := report.ParseArchcheckJSONStrict(res.Stdout)
	if err != nil {
		return lintRun{}, fmt.Errorf("archcheck: %w", err)
	}
	return lintRun{findings: findings, exitCode: res.ExitCode, ran: true}, nil
}

func trimToLines(s string, maxLines int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	return strings.Join(lines[len(lines)-maxLines:], "\n")
}
