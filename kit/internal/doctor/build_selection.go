package doctor

// Build-selection warnings for `gek doctor`: estimate which inventoried .go
// files the active tools would select for the probed target (GOOS, GOARCH,
// CGO_ENABLED, resolved tags), separating intentional narrowing (filename
// constraints, build tags, cgo-disabled import "C") from unavailable evidence
// (probe failure, unsupported build options, invalid directives, unreadable or
// unparseable sources, incomplete module walks). Warnings are advisory and
// never claim a tool ran.

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/runner"
)

const buildTargetProbeTimeout = 5 * time.Second

const (
	catFilename      = "filename constraint (GOOS/GOARCH)"
	catBuildTags     = "build constraints/tags"
	catCgoImportC    = `cgo disabled (import "C")`
	catInvalidDirect = "invalid build directive"
	catUnreadable    = "unreadable source"
	catUnparseable   = "unparseable source"
)

// buildTarget is the probed environment used to estimate file selection.
type buildTarget struct {
	GOOS       string
	GOARCH     string
	CGOEnabled string
	Tags       []string
}

// selectionFile is one processed inventoried file and its display metadata.
type selectionFile struct {
	rel       string // scan-root-relative slash path
	isTest    bool
	generated bool
	detail    string // sanitized optional evidence detail
}

// modSelectionFindings aggregates one module's build-selection estimate.
type modSelectionFindings struct {
	total           int
	selected        int
	excluded        map[string][]selectionFile
	unavailable     map[string][]selectionFile
	walkReasons     []string
	testOrGenerated bool
}

func newModSelectionFindings() modSelectionFindings {
	return modSelectionFindings{
		excluded:    map[string][]selectionFile{},
		unavailable: map[string][]selectionFile{},
	}
}

// isKnownGOOS mirrors go/build's syslist.KnownOS so an unknown probed target
// is treated as unavailable evidence instead of being silently misclassified
// by filename suffix matching.
func isKnownGOOS(v string) bool {
	switch v {
	case "aix", "android", "darwin", "dragonfly", "freebsd", "hurd", "illumos",
		"ios", "js", "linux", "nacl", "netbsd", "openbsd", "plan9", "solaris",
		"wasip1", "windows", "zos":
		return true
	}
	return false
}

// isKnownGOARCH mirrors go/build's syslist.KnownArch.
func isKnownGOARCH(v string) bool {
	switch v {
	case "386", "amd64", "amd64p32", "arm", "armbe", "arm64", "arm64be",
		"loong64", "mips", "mipsle", "mips64", "mips64le", "mips64p32",
		"mips64p32le", "ppc", "ppc64", "ppc64le", "riscv", "riscv64", "s390",
		"s390x", "sparc", "sparc64", "wasm":
		return true
	}
	return false
}

// diagnoseBuildSelection probes the target once and emits concise per-module
// warnings for excluded files and unavailable evidence. error is reserved for
// cancellation (exit 2).
func diagnoseBuildSelection(ctx context.Context, env []string, dir string, tags []string, active []modules.Module, inv fileInventory) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	totalFiles, modRels := inventorySummary(inv)
	if totalFiles == 0 && len(inv.allReasons()) == 0 {
		return nil, nil
	}
	goPath := lookPath(env, "go")
	if goPath == "" {
		return []string{unavailableBuildSelectionWarning(
			"go tool not found in env PATH; cannot probe GOOS/GOARCH/CGO_ENABLED via 'go env'",
			totalFiles, modRels)}, nil
	}
	target, probeErr, err := probeBuildTarget(ctx, env, dir, goPath, tags)
	if err != nil {
		return nil, err
	}
	if probeErr != "" {
		return []string{unavailableBuildSelectionWarning(probeErr, totalFiles, modRels)}, nil
	}
	if goflagsErr := checkGOFLAGS(env); goflagsErr != "" {
		return []string{unavailableBuildSelectionWarning(goflagsErr, totalFiles, modRels)}, nil
	}

	scanRoot := modules.EvalSymlinks(dir)
	modPathByRel := make(map[string]string, len(active))
	for _, m := range active {
		modPathByRel[m.RelDir] = m.ModulePath
	}
	bctx := build.Context{
		GOOS:        target.GOOS,
		GOARCH:      target.GOARCH,
		CgoEnabled:  target.CGOEnabled == "1",
		BuildTags:   target.Tags,
		UseAllFiles: false,
		Compiler:    build.Default.Compiler,
		ReleaseTags: build.Default.ReleaseTags,
	}
	var warnings []string
	for _, rel := range inv.moduleRels() {
		findings := analyzeModuleBuildSelection(scanRoot, rel, inv, &bctx, target)
		if len(findings.excluded) == 0 && len(findings.unavailable) == 0 && len(findings.walkReasons) == 0 {
			continue
		}
		if w := formatModuleBuildWarning(rel, modPathByRel[rel], scanRoot, target, findings); w != "" {
			warnings = append(warnings, w)
		}
	}
	return warnings, nil
}

// inventorySummary counts inventoried .go files and lists the module scope.
func inventorySummary(inv fileInventory) (int, []string) {
	rels := inv.moduleRels()
	total := 0
	for _, rel := range rels {
		total += len(inv.filesByMod[rel])
	}
	return total, rels
}

// unavailableBuildSelectionWarning explains why build selection could not be
// established; it never falls back to host defaults or claims "all selected".
func unavailableBuildSelectionWarning(reason string, files int, modRels []string) string {
	scope := "no active module"
	if len(modRels) > 0 {
		scope = "modules " + strings.Join(modRels, ", ")
	}
	return fmt.Sprintf(
		"build selection estimate unavailable: %s — build constraints were not evaluated for %d Go files under %s; no host-default fallback was used (selection estimate only, not a tool run)",
		reason, files, scope)
}

// probeBuildTarget asks the trusted go binary for the effective target of dir
// under env. Probe failures return a concise reason (warnings only); only
// parent-context cancellation returns an error (exit 2).
func probeBuildTarget(ctx context.Context, env []string, dir, goPath string, tags []string) (buildTarget, string, error) {
	if err := ctx.Err(); err != nil {
		return buildTarget{}, "", err
	}
	probeCtx, cancel := context.WithTimeout(ctx, buildTargetProbeTimeout)
	defer cancel()
	res := (runner.OSExecutor{}).Run(probeCtx, dir, env, goPath, "env", "-json", "GOOS", "GOARCH", "CGO_ENABLED")
	if err := ctx.Err(); err != nil {
		return buildTarget{}, "", err
	}
	if probeCtx.Err() != nil {
		return buildTarget{}, "'go env -json GOOS GOARCH CGO_ENABLED' probe failed (timed out)", nil
	}
	if res.Err != nil || res.ExitCode != 0 {
		if res.ExitCode > 0 {
			return buildTarget{}, fmt.Sprintf("'go env -json GOOS GOARCH CGO_ENABLED' probe failed (exit status %d)", res.ExitCode), nil
		}
		return buildTarget{}, "'go env -json GOOS GOARCH CGO_ENABLED' probe failed (could not execute)", nil
	}
	var out struct {
		GOOS       string `json:"GOOS"`
		GOARCH     string `json:"GOARCH"`
		CGOEnabled string `json:"CGO_ENABLED"`
	}
	if err := json.Unmarshal(res.Stdout, &out); err != nil {
		return buildTarget{}, "'go env -json GOOS GOARCH CGO_ENABLED' probe failed (invalid JSON output)", nil
	}
	if out.GOOS == "" || out.GOARCH == "" || out.CGOEnabled == "" {
		return buildTarget{}, "'go env -json GOOS GOARCH CGO_ENABLED' probe failed (empty GOOS/GOARCH/CGO_ENABLED)", nil
	}
	if out.CGOEnabled != "0" && out.CGOEnabled != "1" {
		return buildTarget{}, "'go env -json GOOS GOARCH CGO_ENABLED' probe failed (unsupported CGO_ENABLED value; want 0 or 1)", nil
	}
	if !isKnownGOOS(out.GOOS) || !isKnownGOARCH(out.GOARCH) {
		return buildTarget{}, "'go env -json GOOS GOARCH CGO_ENABLED' probe failed (unsupported GOOS/GOARCH target)", nil
	}
	return buildTarget{
		GOOS:       out.GOOS,
		GOARCH:     out.GOARCH,
		CGOEnabled: out.CGOEnabled,
		Tags:       append([]string{}, tags...),
	}, "", nil
}

// checkGOFLAGS rejects unparseable GOFLAGS and options that change Go file
// selection in ways go/build.Context cannot model. Supported -tags values are
// already reflected in the resolved tags.
func checkGOFLAGS(env []string) string {
	raw := strings.TrimSpace(envLookup(env, "GOFLAGS"))
	if raw == "" {
		return ""
	}
	tokens, ok := splitGOFLAGSTokens(raw)
	if !ok {
		return "unparseable GOFLAGS"
	}
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if !strings.HasPrefix(tok, "-") {
			continue
		}
		name := strings.TrimLeft(tok, "-")
		if name == "" {
			continue
		}
		hasValue := false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			name = name[:eq]
			hasValue = true
		}
		switch name {
		case "C", "race", "msan", "asan", "overlay", "compiler", "gccgoflags":
			return fmt.Sprintf("unsupported GOFLAGS option -%s for build selection", name)
		case "tags":
			if !hasValue && i+1 < len(tokens) {
				i++
			}
		case "a", "n", "p", "v", "work", "x", "asmflags", "buildmode", "buildvcs",
			"cover", "covermode", "coverpkg", "gcflags",
			"installsuffix", "json", "ldflags", "linkshared", "mod", "modcacherw",
			"modfile", "pgo", "pkgdir", "trimpath", "toolexec":
			if !hasValue && goflagsTakesValue(name) && i+1 < len(tokens) {
				i++
			}
		default:
			return fmt.Sprintf("unsupported GOFLAGS option -%s for build selection", name)
		}
	}
	return ""
}

func goflagsTakesValue(name string) bool {
	switch name {
	case "tags", "p", "asmflags", "buildmode", "covermode", "coverpkg",
		"gcflags", "installsuffix", "ldflags", "mod", "modfile", "pgo", "pkgdir",
		"toolexec":
		return true
	}
	return false
}

// splitGOFLAGSTokens tokenizes GOFLAGS like Go's quoted-field parsing and
// reports unbalanced quotes as unparseable.
func splitGOFLAGSTokens(s string) ([]string, bool) {
	var out []string
	var cur strings.Builder
	var quote rune
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
		case r == ' ' || r == '\t' || r == '\n':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	if quote != 0 {
		return nil, false
	}
	flush()
	return out, true
}

// analyzeModuleBuildSelection classifies every inventoried file of one module
// against the probed target.
func analyzeModuleBuildSelection(scanRoot, relDir string, inv fileInventory, bctx *build.Context, target buildTarget) modSelectionFindings {
	findings := newModSelectionFindings()
	files := append([]string{}, inv.filesByMod[relDir]...)
	sort.Strings(files)
	findings.total = len(files)
	for _, rel := range files {
		classifySelectionFile(scanRoot, rel, bctx, target, &findings)
	}
	findings.walkReasons = sanitizedReasons(inv.reasonsByMod[relDir], scanRoot)
	return findings
}

// classifySelectionFile records one file's selection outcome.
func classifySelectionFile(scanRoot, rel string, bctx *build.Context, target buildTarget, findings *modSelectionFindings) {
	abs := filepath.Join(scanRoot, filepath.FromSlash(rel))
	dir, base := filepath.Dir(abs), filepath.Base(abs)
	sf := selectionFile{rel: rel, isTest: strings.HasSuffix(base, "_test.go")}
	src, err := os.ReadFile(abs)
	if err != nil {
		sf.detail = pathErrorCause(err).Error()
		addUnavailable(findings, catUnreadable, sf)
		return
	}
	f, parseErr := parser.ParseFile(token.NewFileSet(), rel, src, parser.ParseComments|parser.SkipObjectResolution)
	if f != nil && ast.IsGenerated(f) {
		sf.generated = true
	}
	match, matchErr := bctx.MatchFile(dir, base)
	if matchErr != nil {
		sf.detail = trimFilePrefix(sanitizeBuildText(firstErrorLine(matchErr), scanRoot), base)
		addUnavailable(findings, catInvalidDirect, sf)
		return
	}
	parseOK := parseErr == nil
	if parseErr != nil {
		sf.detail = trimFilePrefix(sanitizeBuildText(firstErrorLine(parseErr), scanRoot), rel)
		addUnavailable(findings, catUnparseable, sf)
	}
	if !match {
		cat := catBuildTags
		if filenameConstraintExcluded(base, target) {
			cat = catFilename
		}
		addExcluded(findings, cat, sf)
		return
	}
	if target.CGOEnabled == "0" && importsC(f) {
		addExcluded(findings, catCgoImportC, sf)
		return
	}
	if parseOK {
		findings.selected++
	}
}

func addExcluded(findings *modSelectionFindings, cat string, sf selectionFile) {
	findings.excluded[cat] = append(findings.excluded[cat], sf)
	if sf.isTest || sf.generated {
		findings.testOrGenerated = true
	}
}

func addUnavailable(findings *modSelectionFindings, cat string, sf selectionFile) {
	findings.unavailable[cat] = append(findings.unavailable[cat], sf)
	if sf.isTest || sf.generated {
		findings.testOrGenerated = true
	}
}

// filenameConstraintExcluded mirrors go/build goodOSArchFile: it reports
// whether a GOOS/GOARCH filename suffix excludes base from target.
func filenameConstraintExcluded(base string, target buildTarget) bool {
	name := base
	if i := strings.IndexByte(name, '.'); i >= 0 {
		name = name[:i]
	}
	i := strings.IndexByte(name, '_')
	if i < 0 {
		return false
	}
	parts := strings.Split(name[i:], "_")
	if n := len(parts); n > 0 && parts[n-1] == "test" {
		parts = parts[:n-1]
	}
	n := len(parts)
	if n >= 2 && isKnownGOOS(parts[n-2]) && isKnownGOARCH(parts[n-1]) {
		return parts[n-2] != target.GOOS || parts[n-1] != target.GOARCH
	}
	if n >= 1 {
		switch last := parts[n-1]; {
		case isKnownGOOS(last):
			return last != target.GOOS
		case isKnownGOARCH(last):
			return last != target.GOARCH
		}
	}
	return false
}

// importsC reports whether the parsed file imports "C".
func importsC(f *ast.File) bool {
	if f == nil {
		return false
	}
	for _, imp := range f.Imports {
		if imp == nil || imp.Path == nil {
			continue
		}
		if path, err := strconv.Unquote(imp.Path.Value); err == nil && path == "C" {
			return true
		}
	}
	return false
}

func firstErrorLine(err error) string {
	s := strings.TrimSpace(err.Error())
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

func trimFilePrefix(s, prefix string) string {
	s = strings.TrimPrefix(s, prefix+": ")
	return strings.TrimPrefix(s, prefix+":")
}

// sanitizedReasons returns sorted, unique, path-sanitized walk reasons.
func sanitizedReasons(reasons []string, scanRoot string) []string {
	if len(reasons) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range reasons {
		r = sanitizeBuildText(r, scanRoot)
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// sanitizeBuildText removes absolute scan-root spellings from warning text.
func sanitizeBuildText(s string, roots ...string) string {
	for _, root := range roots {
		if root == "" || root == "." {
			continue
		}
		s = strings.ReplaceAll(s, root+string(filepath.Separator), "")
		s = strings.ReplaceAll(s, root, ".")
	}
	return s
}

// formatModuleBuildWarning renders one concise grouped warning per module.
func formatModuleBuildWarning(modRel, modPath, scanRoot string, target buildTarget, findings modSelectionFindings) string {
	where := modRel
	if modPath != "" {
		where = fmt.Sprintf("%s (%s)", modRel, modPath)
	}
	tags := "none"
	if len(target.Tags) > 0 {
		tags = strings.Join(target.Tags, ",")
	}
	var b strings.Builder
	fmt.Fprintf(&b,
		"build selection estimate for module %s at target GOOS=%s GOARCH=%s CGO_ENABLED=%s tags=%s (selection estimate only, not a tool run): selected %d of %d Go files",
		where, target.GOOS, target.GOARCH, target.CGOEnabled, tags, findings.selected, findings.total)
	for _, cat := range []string{catFilename, catBuildTags, catCgoImportC} {
		if files := findings.excluded[cat]; len(files) > 0 {
			fmt.Fprintf(&b, "; excluded by target [%s]: %d file(s): %s",
				cat, len(files), formatSelectionExamples(files, scanRoot))
		}
	}
	if len(findings.walkReasons) > 0 {
		reasons, omitted := capExamples(findings.walkReasons, maxSelectionExamples)
		if omitted > 0 {
			fmt.Fprintf(&b, "; module walk incomplete: %s (+%d more)", strings.Join(reasons, "; "), omitted)
		} else {
			fmt.Fprintf(&b, "; module walk incomplete: %s", strings.Join(reasons, "; "))
		}
	}
	for _, cat := range []string{catInvalidDirect, catUnparseable, catUnreadable} {
		if files := findings.unavailable[cat]; len(files) > 0 {
			fmt.Fprintf(&b, "; unavailable evidence [%s]: %d file(s): %s",
				cat, len(files), formatSelectionExamples(files, scanRoot))
		}
	}
	if findings.testOrGenerated {
		b.WriteString("; note: [test] marks *_test.go and [generated] marks generated files; excluded tests or generated files alone do not prove an analysis gap")
	}
	return b.String()
}

const maxSelectionExamples = 5

func capExamples(items []string, limit int) (shown []string, omitted int) {
	if len(items) <= limit {
		return items, 0
	}
	return items[:limit], len(items) - limit
}

// formatSelectionExamples sorts by scan-root-relative path, caps at five
// examples, appends an omitted count, and marks test/generated files.
func formatSelectionExamples(files []selectionFile, scanRoot string) string {
	sorted := append([]selectionFile{}, files...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].rel != sorted[j].rel {
			return sorted[i].rel < sorted[j].rel
		}
		return sorted[i].detail < sorted[j].detail
	})
	shown := sorted
	omitted := 0
	if len(sorted) > maxSelectionExamples {
		shown = sorted[:maxSelectionExamples]
		omitted = len(sorted) - maxSelectionExamples
	}
	parts := make([]string, 0, len(shown))
	for _, sf := range shown {
		item := sf.rel
		var markers []string
		if sf.isTest {
			markers = append(markers, "test")
		}
		if sf.generated {
			markers = append(markers, "generated")
		}
		if len(markers) > 0 {
			item += " [" + strings.Join(markers, ",") + "]"
		}
		if sf.detail != "" {
			item += " (" + sanitizeBuildText(sf.detail, scanRoot) + ")"
		}
		parts = append(parts, item)
	}
	out := strings.Join(parts, ", ")
	if omitted > 0 {
		out += fmt.Sprintf(" (+%d more)", omitted)
	}
	return out
}
