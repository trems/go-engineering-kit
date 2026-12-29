package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/projectcfg"
	"github.com/trems/go-engineering-kit/kit/internal/report"
	"github.com/trems/go-engineering-kit/kit/internal/severity"
)

// devSession accumulates per-tool findings, status, and fatal (exit 2) errors
// across all active modules so one failing tool/module never hides the rest.
type devSession struct {
	p        *prepared
	findings []report.Finding
	stats    map[string]report.ToolStat
	fatals   []error
	checked  []string
}

func newDevSession(p *prepared) *devSession {
	return &devSession{p: p, stats: map[string]report.ToolStat{}}
}

func (s *devSession) addFatal(err error) {
	if err != nil {
		s.fatals = append(s.fatals, err)
	}
}

func (s *devSession) mergeStat(tool string, st report.ToolStat) {
	cur := s.stats[tool]
	cur.Ran = cur.Ran || st.Ran
	if st.ExitCode > cur.ExitCode {
		cur.ExitCode = st.ExitCode
	}
	cur.Findings += st.Findings
	s.stats[tool] = cur
}

func (p *prepared) rawDevFinding(tool, rule, rawFile string, line, col int, m modules.Module, msg string) report.Finding {
	repoFile := diff.NormalizeToRepo(p.repoRoot, m.AbsDir, rawFile)
	return report.Finding{
		Tool:     tool,
		Rule:     rule,
		Severity: string(severity.Blocking),
		Module:   m.RelDir,
		Package:  p.packageOf(repoFile, m),
		File:     p.displayFile(repoFile, m),
		Line:     line,
		Column:   col,
		Category: report.Categorize(repoFile, p.repoRoot),
		Message:  msg,
	}
}

// moduleGoFiles lists .go files owned by one module, skipping nested modules
// and ignore dirs (vendor, testdata, node_modules, .git).
func (p *prepared) moduleGoFiles(m modules.Module) ([]string, error) {
	var files []string
	err := filepath.WalkDir(m.AbsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != m.AbsDir && (modules.IsSkipDir(d.Name()) || hasOwnGoMod(path)) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		rel, err := filepath.Rel(m.AbsDir, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

const gofmtBatchSize = 200

// runGofmt lists unformatted files owned by one module; gofmt itself failing
// to execute is fatal (exit 2), unformatted files are findings (exit 1).
func (p *prepared) runGofmt(m modules.Module) ([]report.Finding, report.ToolStat, error) {
	files, err := p.moduleGoFiles(m)
	if err != nil {
		return nil, report.ToolStat{Ran: true, ExitCode: 2}, fmt.Errorf("gofmt: %w", err)
	}
	if len(files) == 0 {
		return nil, report.ToolStat{Ran: true}, nil
	}
	var unformatted []string
	for start := 0; start < len(files); start += gofmtBatchSize {
		end := start + gofmtBatchSize
		if end > len(files) {
			end = len(files)
		}
		args := append([]string{"-l"}, files[start:end]...)
		res := p.exec.Run(p.ctx, m.AbsDir, p.baseEnv(), "gofmt", args...)
		if res.Err != nil {
			return nil, report.ToolStat{Ran: true, ExitCode: 2}, fmt.Errorf("gofmt failed to run: %w", res.Err)
		}
		if res.ExitCode != 0 {
			return nil, report.ToolStat{Ran: true, ExitCode: 2}, runError("gofmt", res, "")
		}
		for _, raw := range strings.Split(string(res.Stdout), "\n") {
			if file := strings.TrimSpace(raw); file != "" {
				unformatted = append(unformatted, file)
			}
		}
	}
	var findings []report.Finding
	for _, file := range unformatted {
		findings = append(findings, p.rawDevFinding("gofmt", "gofmt", file, 0, 0, m, "file is not formatted (run: gofmt -w .)"))
	}
	st := report.ToolStat{Ran: true, Findings: len(findings)}
	if len(findings) > 0 {
		st.ExitCode = 1
	}
	return findings, st, nil
}

type goDiag struct {
	file string
	line int
	col  int
	msg  string
}

// parseGoDiagLine parses a compiler/vet diagnostic line of the form
// file.go:line[:col]: message.
func parseGoDiagLine(line string) (goDiag, bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return goDiag{}, false
	}
	idx := strings.Index(line, ".go:")
	if idx < 0 {
		return goDiag{}, false
	}
	file := line[:idx+3]
	rest := line[idx+4:]
	parts := strings.SplitN(rest, ":", 3)
	lineNum, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || lineNum < 1 {
		return goDiag{}, false
	}
	d := goDiag{file: file, line: lineNum}
	msg := ""
	if len(parts) == 3 {
		if col, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil && col > 0 {
			d.col = col
			msg = parts[2]
		} else {
			// Message itself contains a colon: keep parts[1] as its start.
			msg = parts[1] + ":" + parts[2]
		}
	} else if len(parts) == 2 {
		msg = parts[1]
	}
	d.msg = strings.TrimSpace(msg)
	if d.msg == "" {
		return goDiag{}, false
	}
	return d, true
}

func (p *prepared) parseVetFindings(m modules.Module, res Result) []report.Finding {
	var findings []report.Finding
	for _, data := range [][]byte{res.Stdout, res.Stderr} {
		for _, raw := range strings.Split(string(data), "\n") {
			d, ok := parseGoDiagLine(raw)
			if !ok {
				continue
			}
			findings = append(findings, p.rawDevFinding("go-vet", "go-vet", d.file, d.line, d.col, m, d.msg))
		}
	}
	return findings
}

// runGoVet runs `go vet ./...` with tags propagated; vet diagnostics are
// findings (exit 1), while load/build failures fail closed (exit 2).
func (p *prepared) runGoVet(m modules.Module) ([]report.Finding, report.ToolStat, error) {
	args := BuildGoVetArgs(p.tags)
	res := p.exec.Run(p.ctx, m.AbsDir, p.goflagsEnv(), "go", args...)
	if res.Err != nil {
		return nil, report.ToolStat{Ran: true, ExitCode: 2}, fmt.Errorf("go vet failed to run: %w", res.Err)
	}
	switch res.ExitCode {
	case 0:
		return nil, report.ToolStat{Ran: true}, nil
	case 1:
		findings := p.parseVetFindings(m, res)
		if len(findings) == 0 {
			return nil, report.ToolStat{Ran: true, ExitCode: 2}, runError("go vet", res, "build/setup/load failed")
		}
		return findings, report.ToolStat{Ran: true, ExitCode: 1, Findings: len(findings)}, nil
	default:
		return nil, report.ToolStat{Ran: true, ExitCode: 2}, runError("go vet", res, "")
	}
}

// buildGoTestDevArgs builds go test -json argv with tags and optional -race.
func buildGoTestDevArgs(tags []string, race bool) []string {
	args := BuildGoTestArgs(tags, "")
	extra := []string{"-json"}
	if race {
		extra = append([]string{"-race"}, extra...)
	}
	return append([]string{args[0]}, append(extra, args[1:]...)...)
}

// raceDetectorUnavailable reports whether go test output shows the race
// detector cannot run (CGO disabled or no C compiler available).
func raceDetectorUnavailable(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "requires cgo") ||
		strings.Contains(lower, "cgo_enabled=0") ||
		strings.Contains(lower, "c compiler") ||
		(strings.Contains(lower, "cgo:") && strings.Contains(lower, "not found"))
}

// runGoTest runs `go test -json [-race] ./...` for one module. A real test
// failure is a blocking finding (exit 1); a build/setup/load failure or an
// unavailable race detector is fatal (exit 2).
func (p *prepared) runGoTest(m modules.Module, race bool) ([]report.Finding, report.ToolStat, error) {
	args := buildGoTestDevArgs(p.tags, race)
	res := p.exec.Run(p.ctx, m.AbsDir, p.goflagsEnv(), "go", args...)
	if res.Err != nil {
		return nil, report.ToolStat{Ran: true, ExitCode: 2}, fmt.Errorf("go test failed to run: %w", res.Err)
	}
	if race && res.ExitCode != 0 && raceDetectorUnavailable(string(res.Stdout)+"\n"+string(res.Stderr)) {
		return nil, report.ToolStat{Ran: true, ExitCode: 2}, errors.New("go test -race unavailable: race detector requires cgo; set CGO_ENABLED=1 and install a C compiler (gcc or clang)")
	}
	if res.ExitCode == 0 {
		return nil, report.ToolStat{Ran: true}, nil
	}
	if res.ExitCode != 1 {
		return nil, report.ToolStat{Ran: true, ExitCode: 2}, runError("go test", res, "")
	}
	gt := parseGoTestOutput(res.Stdout, res.Stderr)
	if gt.BuildFail || !gt.TestFail {
		msg := "go test build/setup/load failed (exit 1)"
		if gt.Summary != "" {
			msg += ": " + gt.Summary
		}
		return nil, report.ToolStat{Ran: true, ExitCode: 2}, errors.New(msg)
	}
	msg := "go test failed"
	if gt.Summary != "" {
		msg += ": " + gt.Summary
	}
	tool := "go-test"
	if race {
		tool = "go-test-race"
	}
	f := p.rawDevFinding(tool, tool, "", 0, 0, m, msg)
	return []report.Finding{f}, report.ToolStat{Ran: true, ExitCode: 1, Findings: 1}, nil
}

// stepLint runs golangci-lint in full mode for one module and finalizes its
// findings through the severity engine.
func (s *devSession) stepLint(m modules.Module) {
	p := s.p
	cfg, err := p.resolveGolangciConfig(m)
	if err != nil {
		s.mergeStat("golangci-lint", report.ToolStat{Ran: true, ExitCode: 2})
		s.addFatal(err)
		return
	}
	eng, err := p.newEngine(p.resolveArchcheckConfig(m))
	if err != nil {
		s.mergeStat("golangci-lint", report.ToolStat{Ran: true, ExitCode: 2})
		s.addFatal(err)
		return
	}
	lr, err := p.runGolangci(m, cfg, "", false)
	if err != nil {
		s.mergeStat("golangci-lint", report.ToolStat{Ran: true, ExitCode: 2})
		s.addFatal(err)
		return
	}
	findings := p.collectAuditFindings(lr.findings, m, eng)
	s.mergeStat("golangci-lint", report.ToolStat{Ran: true, ExitCode: lr.exitCode, Findings: len(findings)})
	s.findings = append(s.findings, findings...)
}

func (s *devSession) stepGofmt(m modules.Module) {
	findings, st, err := s.p.runGofmt(m)
	s.mergeStat("gofmt", st)
	s.findings = append(s.findings, findings...)
	s.addFatal(err)
}

func (s *devSession) stepVet(m modules.Module) {
	findings, st, err := s.p.runGoVet(m)
	s.mergeStat("go-vet", st)
	s.findings = append(s.findings, findings...)
	s.addFatal(err)
}

func (s *devSession) stepTest(m modules.Module, race bool) {
	findings, st, err := s.p.runGoTest(m, race)
	tool := "go-test"
	if race {
		tool = "go-test-race"
	}
	s.mergeStat(tool, st)
	s.findings = append(s.findings, findings...)
	s.addFatal(err)
}

func (s *devSession) stepArch(m modules.Module) {
	_, findings, err := s.p.archModuleCheck(m, s.stats)
	s.findings = append(s.findings, findings...)
	s.addFatal(err)
}

// checkModule runs gofmt, go vet, golangci-lint and (unless fast) go test.
func (s *devSession) checkModule(m modules.Module, fast bool) {
	s.stepGofmt(m)
	s.stepVet(m)
	s.stepLint(m)
	if !fast {
		s.stepTest(m, false)
	}
}

func (s *devSession) finish(command string) (string, int, error) {
	p := s.p
	if err := p.ctx.Err(); err != nil {
		s.addFatal(err)
	}
	findings := dedupeFindings(s.findings)
	mods := p.moduleLabels()
	rep := report.NewReport(command, mods, p.tags, findings)
	rep.ModulePlan = p.buildModulePlan(s.checked, mods, "not checked")
	rep.Context = p.reportContext()
	rep.Versions = p.versions
	for tool, st := range s.stats {
		st.Findings = rep.Summary.ByTool[tool]
		s.stats[tool] = st
	}
	rep.ToolStats = s.stats
	for _, fatal := range s.fatals {
		rep.Notes = append(rep.Notes, "error: "+fatal.Error())
	}
	code := DecideExit(rep, PolicyOptions{ReportOnly: p.opts.ReportOnly, FailOnAdvisory: p.opts.FailOnAdvisory, HasFatal: len(s.fatals) > 0})
	out, err := p.render(rep, code)
	if err != nil {
		return "", 2, err
	}
	if len(s.fatals) > 0 {
		return out, code, errors.Join(s.fatals...)
	}
	return out, code, nil
}

// Check runs gofmt, go vet, golangci-lint and (unless --fast) go test across
// all active modules.
func Check(opts Options) (string, int, error) {
	p, err := prepare(opts, false, true, projectcfg.ApplyCheck())
	if err != nil {
		return "", 2, err
	}
	if err := p.moduleCoverageGuard(); err != nil {
		return "", 2, err
	}
	s := newDevSession(p)
	for _, m := range p.mods {
		s.checked = append(s.checked, m.RelDir)
		s.checkModule(m, p.opts.Fast)
	}
	return s.finish("check")
}

// Verify runs the full gate: check steps, go test -race, and one
// archModuleCheck per module.
func Verify(opts Options) (string, int, error) {
	p, err := prepare(opts, false, true, projectcfg.ApplyVerify())
	if err != nil {
		return "", 2, err
	}
	if err := p.moduleCoverageGuard(); err != nil {
		return "", 2, err
	}
	s := newDevSession(p)
	for _, m := range p.mods {
		s.checked = append(s.checked, m.RelDir)
		s.checkModule(m, false)
		s.stepTest(m, true)
		s.stepArch(m)
	}
	return s.finish("verify")
}

func runDevTests(command string, opts Options, race bool) (string, int, error) {
	p, err := prepare(opts, false, true, projectcfg.ApplyTest())
	if err != nil {
		return "", 2, err
	}
	if err := p.moduleCoverageGuard(); err != nil {
		return "", 2, err
	}
	s := newDevSession(p)
	for _, m := range p.mods {
		s.checked = append(s.checked, m.RelDir)
		s.stepTest(m, race)
	}
	return s.finish(command)
}

// Test runs `go test ./...` across all active modules.
func Test(opts Options) (string, int, error) {
	return runDevTests("test", opts, false)
}

// TestRace runs `go test -race ./...` across all active modules.
func TestRace(opts Options) (string, int, error) {
	return runDevTests("test-race", opts, true)
}
