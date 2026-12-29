// Package mutate implements `gek mutate`: an opt-in, fail-closed wrapper
// around Gremlins v0.10.2 for incremental mutation testing. It never imports
// Gremlins and never fetches binaries; it verifies the pinned version,
// isolates config/env/snapshot, and renders a compact or JSON report.
package mutate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// Mutation statuses reported by Gremlins v0.10.2.
const (
	statusKilled      = "KILLED"
	statusLived       = "LIVED"
	statusNotCovered  = "NOT COVERED"
	statusSkipped     = "SKIPPED"
	statusNotViable   = "NOT VIABLE"
	statusTimedOut    = "TIMED OUT"
	statusRunTimedOut = "RUN TIMED OUT"
	statusErrored     = "ERRORED"
	statusFlaky       = "FLAKY"
)

// knownStatus reports whether s is a Gremlins v0.10.2 mutation status.
func knownStatus(s string) bool {
	switch s {
	case statusKilled, statusLived, statusNotCovered, statusSkipped,
		statusNotViable, statusTimedOut, statusRunTimedOut, statusErrored, statusFlaky:
		return true
	}
	return false
}

// Counts are the scope and per-status tallies for one module, one file, or
// the whole report.
type Counts struct {
	TotalDiscovered  int `json:"total_discovered"`
	InScope          int `json:"in_scope"`
	OutOfDiffSkipped int `json:"out_of_diff_skipped"`
	Killed           int `json:"killed"`
	Lived            int `json:"lived"`
	NotCovered       int `json:"not_covered"`
	NotViable        int `json:"not_viable"`
	TimedOut         int `json:"timed_out"`
	RunTimedOut      int `json:"run_timed_out"`
	Errored          int `json:"errored"`
	Flaky            int `json:"flaky"`
	Skipped          int `json:"skipped"`
	Tested           int `json:"tested"`
	MatchedFiles     int `json:"matched_files"`
}

// Hotspot is one surviving or uncovered mutant worth inspecting.
type Hotspot struct {
	Module   string `json:"module"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Status   string `json:"status"`
	Mutator  string `json:"mutator"`
	MutantID string `json:"mutant_id"`
}

// FileSummary is the per-file tally; Efficacy is nil for unmeasured files
// (zero killed+lived denominator).
type FileSummary struct {
	Module   string   `json:"module"`
	File     string   `json:"file"`
	Counts   Counts   `json:"counts"`
	Efficacy *float64 `json:"efficacy"`
}

// ModuleResult is one Gremlins run over one Go module.
type ModuleResult struct {
	Module           string        `json:"module"`
	GoModule         string        `json:"go_module"`
	Status           string        `json:"status"`
	BaselineVerified bool          `json:"baseline_verified"`
	VerdictPass      bool          `json:"verdict_pass"`
	VerdictExitCode  int           `json:"verdict_exit_code"`
	Totals           Counts        `json:"totals"`
	Efficacy         *float64      `json:"efficacy"`
	Coverage         *float64      `json:"coverage"`
	Files            []FileSummary `json:"files"`
	Hotspots         []Hotspot     `json:"hotspots"`
}

// Report is the full `gek mutate` result (also the JSON document).
type Report struct {
	Status          string         `json:"status"`
	Mode            string         `json:"mode,omitempty"`
	Dir             string         `json:"dir,omitempty"`
	MultiModule     string         `json:"multi_module,omitempty"`
	Timeout         string         `json:"timeout,omitempty"`
	GremlinsVersion string         `json:"gremlins_version,omitempty"`
	Reason          string         `json:"reason,omitempty"`
	Caveat          string         `json:"caveat,omitempty"`
	Totals          Counts         `json:"totals"`
	Efficacy        *float64       `json:"efficacy"`
	Coverage        *float64       `json:"coverage"`
	Modules         []ModuleResult `json:"modules"`
	Files           []FileSummary  `json:"files"`
	Hotspots        []Hotspot      `json:"hotspots"`
	ExitCode        int            `json:"exit_code"`
}

// rawReport mirrors Gremlins v0.10.2's JSON schema 1. Pointer fields detect
// missing required keys; unknown/additive fields are ignored.
type rawReport struct {
	SchemaVersion      *int           `json:"schema_version"`
	GoModule           *string        `json:"go_module"`
	Files              *[]rawFile     `json:"files"`
	MutantsTotal       int            `json:"mutants_total"`
	MutantsKilled      int            `json:"mutants_killed"`
	MutantsLived       int            `json:"mutants_lived"`
	MutantsNotCovered  int            `json:"mutants_not_covered"`
	MutantsNotViable   int            `json:"mutants_not_viable"`
	MutantsTimedOut    int            `json:"mutants_timed_out"`
	MutantsRunTimedOut int            `json:"mutants_run_timed_out"`
	MutantsErrored     int            `json:"mutants_errored"`
	MutantsFlaky       int            `json:"mutants_flaky"`
	MutantsSkipped     int            `json:"mutants_skipped"`
	MutantsRunnable    int            `json:"mutants_runnable"`
	BaselineVerified   *bool          `json:"baseline_verified"`
	Verdict            *rawVerdict    `json:"verdict"`
	Config             map[string]any `json:"config"`
	Diff               *rawDiff       `json:"diff"`
}

type rawFile struct {
	FileName  string        `json:"file_name"`
	Mutations []rawMutation `json:"mutations"`
}

type rawMutation struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	Type   string `json:"type"`
	Line   int    `json:"line"`
}

type rawVerdict struct {
	Pass         bool `json:"pass"`
	Tested       int  `json:"tested"`
	MatchedFiles *int `json:"matched_files"`
	ExitCode     *int `json:"exit_code"`
}

type rawDiff struct {
	Files []struct {
		FileName string `json:"file_name"`
		Walked   bool   `json:"walked"`
	} `json:"files"`
}

// ambientConfigMaxima are the isolated-config keys whose benign values the
// report must carry (the static Gremlins v0.10.2 defaults): a missing key or
// any other value means ambient environment/module-root config leaked into
// the run. Dynamic keys (unleash.diff, unleash.tags, unleash.output,
// unleash.test-map-dir) are validated by the runner, which knows the
// expected values; ParseGremlinsReport's signature stays fixed.
func ambientConfigMaxima() []struct {
	key    string
	benign string
} {
	return []struct {
		key    string
		benign string
	}{
		{"unleash.threshold.efficacy", "0"},
		{"unleash.threshold.mutant-coverage", "0"},
		{"unleash.threshold.packages", "<nil>"},
		{"unleash.threshold.min-mutants", "0"},
		{"unleash.fail-on", ""},
		{"unleash.cache-dir", ""},
		{"unleash.cache-salt", ""},
		{"unleash.cache-env-ignore", ""},
		{"unleash.ci-output", ""},
		{"unleash.coverage-profile", ""},
		{"unleash.coverage-profile-out", ""},
		{"unleash.exclude-files", "[]"},
		{"unleash.dry-run", "false"},
		{"unleash.integration", "false"},
		{"unleash.schemata", "false"},
		{"unleash.cross-package", "false"},
		{"unleash.mutant", ""},
		{"unleash.coverpkg", ""},
		{"unleash.output-statuses", ""},
		{"unleash.output-diff-statuses", ""},
		{"unleash.retry-timed-out", "false"},
		{"unleash.confirm-kills", "0"},
		// Mutator enable flags at the pinned defaults: a hostile config
		// silently disabling mutators would shrink scope and inflate efficacy.
		{"mutants.arithmetic-base.enabled", "true"},
		{"mutants.conditionals-boundary.enabled", "true"},
		{"mutants.conditionals-negation.enabled", "true"},
		{"mutants.increment-decrement.enabled", "true"},
		{"mutants.invert-assignments.enabled", "true"},
		{"mutants.invert-bitwise.enabled", "false"},
		{"mutants.invert-bwassign.enabled", "true"},
		{"mutants.invert-logical.enabled", "true"},
		{"mutants.invert-loopctrl.enabled", "false"},
		{"mutants.invert-negatives.enabled", "true"},
		{"mutants.remove-self-assignments.enabled", "true"},
	}
}

// ParseGremlinsReport strictly validates one Gremlins v0.10.2 JSON report
// (schema 1) and converts it to a ModuleResult. upstreamExit is the Gremlins
// process exit code the report must agree with. It fails closed on truncated,
// wrong-schema, inconsistent, or environment-leaking reports.
func ParseGremlinsReport(data []byte, moduleRelDir string, upstreamExit int) (ModuleResult, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ModuleResult{}, fmt.Errorf("empty gremlins report (no JSON written)")
	}
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return ModuleResult{}, fmt.Errorf("invalid json in gremlins report: %w", err)
	}
	var raw rawReport
	if err := json.Unmarshal(data, &raw); err != nil {
		return ModuleResult{}, fmt.Errorf("invalid json in gremlins report: %w", err)
	}
	return validateAndConvert(&raw, moduleRelDir, upstreamExit)
}

// rejectDuplicateJSONKeys walks the raw JSON tokens and rejects any object
// with a duplicate key (encoding/json silently keeps the last one).
func rejectDuplicateJSONKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dupKeys(dec); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("trailing data after JSON document")
	}
	return nil
}

func dupKeys(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil // scalar value
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := kt.(string)
			if !ok {
				return fmt.Errorf("non-string object key in JSON")
			}
			// encoding/json matches struct fields case-insensitively, so a
			// case-variant duplicate would silently apply last-wins.
			lower := strings.ToLower(key)
			if seen[lower] {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[lower] = true
			if err := dupKeys(dec); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return err
		}
	case '[':
		for dec.More() {
			if err := dupKeys(dec); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return err
		}
	}
	return nil
}

// validateAndConvert runs every strict cross-check and converts the raw
// report into a ModuleResult with derived totals, efficacy and status.
func validateAndConvert(raw *rawReport, moduleRelDir string, upstreamExit int) (ModuleResult, error) {
	if raw.SchemaVersion == nil || *raw.SchemaVersion != 1 {
		v := "missing"
		if raw.SchemaVersion != nil {
			v = fmt.Sprintf("%d", *raw.SchemaVersion)
		}
		return ModuleResult{}, fmt.Errorf("unsupported gremlins report schema_version %s (want 1)", v)
	}
	if err := checkRequiredFields(raw); err != nil {
		return ModuleResult{}, err
	}
	if err := checkVerdictConsistency(raw, upstreamExit); err != nil {
		return ModuleResult{}, err
	}
	if err := checkUpstreamAgreement(raw, upstreamExit); err != nil {
		return ModuleResult{}, err
	}
	if raw.MutantsRunnable != 0 {
		return ModuleResult{}, fmt.Errorf("gremlins report has %d runnable mutants (isolated run must judge or skip every mutant)", raw.MutantsRunnable)
	}
	// Cross-check matched_files against the walked diff files when the diff
	// section carries entries (fixtures with an empty diff section are
	// accepted as-is).
	if raw.Diff != nil && len(raw.Diff.Files) > 0 {
		walked := 0
		for _, df := range raw.Diff.Files {
			if df.Walked {
				walked++
			}
		}
		if walked != *raw.Verdict.MatchedFiles {
			return ModuleResult{}, fmt.Errorf("gremlins report matched_files=%d does not match %d walked diff files", *raw.Verdict.MatchedFiles, walked)
		}
	}
	if err := checkAmbientConfig(raw.Config); err != nil {
		return ModuleResult{}, err
	}
	for _, df := range diffFileNames(raw.Diff) {
		if err := safeRelPath(df); err != nil {
			return ModuleResult{}, fmt.Errorf("gremlins diff: %w", err)
		}
	}
	mr := ModuleResult{
		Module:           moduleRelDir,
		GoModule:         *raw.GoModule,
		BaselineVerified: *raw.BaselineVerified,
		VerdictPass:      raw.Verdict.Pass,
		VerdictExitCode:  upstreamExit,
		Files:            []FileSummary{},
		Hotspots:         []Hotspot{},
	}
	aggregates := map[string]int{
		statusKilled: raw.MutantsKilled, statusLived: raw.MutantsLived,
		statusNotCovered: raw.MutantsNotCovered, statusNotViable: raw.MutantsNotViable,
		statusTimedOut: raw.MutantsTimedOut, statusRunTimedOut: raw.MutantsRunTimedOut,
		statusErrored: raw.MutantsErrored, statusFlaky: raw.MutantsFlaky,
		statusSkipped: raw.MutantsSkipped,
	}
	if err := checkAggregateSanity(aggregates, raw.MutantsTotal); err != nil {
		return ModuleResult{}, err
	}
	entryStatus, err := convertEntries(*raw.Files, &mr)
	if err != nil {
		return ModuleResult{}, err
	}
	if raw.MutantsTotal != entryStatus["__entries__"] {
		return ModuleResult{}, fmt.Errorf("gremlins report total mismatch: mutants_total=%d but %d mutation entries", raw.MutantsTotal, entryStatus["__entries__"])
	}
	for status, want := range aggregates {
		if entryStatus[status] != want {
			return ModuleResult{}, fmt.Errorf("gremlins report count mismatch: %d entries with status %q but mutants_* says %d", entryStatus[status], status, want)
		}
	}
	// Gremlins v0.10.2 counts every judged mutant as tested (killed, lived,
	// timed out, run-timed-out, errored, flaky, not viable) — not only K+L.
	expectedTested := raw.MutantsKilled + raw.MutantsLived + raw.MutantsTimedOut +
		raw.MutantsRunTimedOut + raw.MutantsErrored + raw.MutantsFlaky + raw.MutantsNotViable
	if raw.Verdict.Tested != expectedTested {
		return ModuleResult{}, fmt.Errorf("gremlins report tested mismatch: verdict.tested=%d but judged mutants sum to %d", raw.Verdict.Tested, expectedTested)
	}
	finalizeModule(&mr, raw)
	return mr, nil
}

// checkRequiredFields rejects reports missing any required schema-1 key.
func checkRequiredFields(raw *rawReport) error {
	for _, req := range []struct {
		missing bool
		key     string
	}{
		{raw.GoModule == nil, "go_module"},
		{raw.Files == nil, "files"},
		{raw.BaselineVerified == nil, "baseline_verified"},
		{raw.Verdict == nil, "verdict"},
		{raw.Config == nil, "config"},
	} {
		if req.missing {
			return fmt.Errorf("gremlins report missing %s", req.key)
		}
	}
	return nil
}

// checkUpstreamAgreement rejects verdict results that contradict the
// Gremlins process exit code.
func checkUpstreamAgreement(raw *rawReport, upstreamExit int) error {
	if upstreamExit == 0 && !*raw.BaselineVerified {
		return fmt.Errorf("gremlins report baseline_verified=false on exit 0")
	}
	if upstreamExit == 0 && !raw.Verdict.Pass {
		return fmt.Errorf("gremlins report verdict.pass=false on exit 0")
	}
	return nil
}

// checkVerdictConsistency cross-checks the verdict object: presence of
// matched_files, non-negative counts, and exit-code agreement.
func checkVerdictConsistency(raw *rawReport, upstreamExit int) error {
	if raw.Verdict.MatchedFiles == nil {
		return fmt.Errorf("gremlins report missing verdict.matched_files")
	}
	if *raw.Verdict.MatchedFiles < 0 {
		return fmt.Errorf("negative matched_files in gremlins report")
	}
	if raw.Verdict.ExitCode != nil && *raw.Verdict.ExitCode != upstreamExit {
		return fmt.Errorf("gremlins verdict exit_code %d does not match upstream exit %d", *raw.Verdict.ExitCode, upstreamExit)
	}
	return nil
}

// checkAmbientConfig requires every isolated-config key to be present with
// its benign value; absence or a different value is a leak (or an empty
// config object bypassing isolation).
func checkAmbientConfig(cfg map[string]any) error {
	for _, leak := range ambientConfigMaxima() {
		v, ok := cfg[leak.key]
		if !ok {
			return fmt.Errorf("gremlins report config missing isolated key %s (empty or tampered config)", leak.key)
		}
		if fmt.Sprint(v) != leak.benign {
			return fmt.Errorf("ambient config leak in config: %s=%v (isolated --config was bypassed)", leak.key, v)
		}
	}
	return nil
}

// checkAggregateSanity rejects negative counts before any cross-check.
func checkAggregateSanity(aggregates map[string]int, total int) error {
	for _, v := range aggregates {
		if v < 0 {
			return fmt.Errorf("negative count in gremlins report")
		}
	}
	if total < 0 {
		return fmt.Errorf("negative count in gremlins report")
	}
	return nil
}

// convertEntries walks all mutation entries, validates statuses and paths,
// tallies per-status counts (plus a total under "__entries__") and collects
// file summaries and hotspots on mr.
func convertEntries(files []rawFile, mr *ModuleResult) (map[string]int, error) {
	entryStatus := map[string]int{"__entries__": 0}
	for _, f := range files {
		if err := safeRelPath(f.FileName); err != nil {
			return nil, fmt.Errorf("gremlins file: %w", err)
		}
		fs := FileSummary{Module: mr.Module, File: f.FileName}
		for _, m := range f.Mutations {
			if !knownStatus(m.Status) {
				return nil, fmt.Errorf("unknown mutation status %q in gremlins report", m.Status)
			}
			if m.Line <= 0 {
				return nil, fmt.Errorf("invalid mutation line %d for %q in gremlins report", m.Line, m.ID)
			}
			if hasControlChars(m.Type) {
				return nil, fmt.Errorf("mutation type contains control characters for %q in gremlins report", m.ID)
			}
			entryStatus["__entries__"]++
			entryStatus[m.Status]++
			tallyMutation(m, &fs)
			if m.Status == statusLived || m.Status == statusNotCovered {
				if m.ID == "" || m.Type == "" {
					return nil, fmt.Errorf("incomplete hotspot entry (id/type) for %q in gremlins report", f.FileName)
				}
				mr.Hotspots = append(mr.Hotspots, Hotspot{
					Module: mr.Module, File: f.FileName, Line: m.Line,
					Status: m.Status, Mutator: m.Type, MutantID: m.ID,
				})
			}
		}
		fs.Counts.Tested = fs.Counts.Killed + fs.Counts.Lived
		fs.Efficacy = pct(fs.Counts.Killed, fs.Counts.Tested)
		mr.Files = append(mr.Files, fs)
	}
	return entryStatus, nil
}

// tallyMutation adds one mutation entry to a file summary.
func tallyMutation(m rawMutation, fs *FileSummary) {
	switch m.Status {
	case statusKilled:
		fs.Counts.Killed++
	case statusLived:
		fs.Counts.Lived++
	case statusNotCovered:
		fs.Counts.NotCovered++
	case statusSkipped:
		fs.Counts.Skipped++
		if m.Reason == "not_in_diff" {
			fs.Counts.OutOfDiffSkipped++
		}
	case statusNotViable:
		fs.Counts.NotViable++
	case statusTimedOut:
		fs.Counts.TimedOut++
	case statusRunTimedOut:
		fs.Counts.RunTimedOut++
	case statusErrored:
		fs.Counts.Errored++
	case statusFlaky:
		fs.Counts.Flaky++
	}
}

// finalizeModule fills the module totals, scope, ratios and status from the
// raw aggregates and the converted file summaries.
func finalizeModule(mr *ModuleResult, raw *rawReport) {
	mr.Totals = Counts{
		TotalDiscovered: raw.MutantsTotal,
		Killed:          raw.MutantsKilled,
		Lived:           raw.MutantsLived,
		NotCovered:      raw.MutantsNotCovered,
		NotViable:       raw.MutantsNotViable,
		TimedOut:        raw.MutantsTimedOut,
		RunTimedOut:     raw.MutantsRunTimedOut,
		Errored:         raw.MutantsErrored,
		Flaky:           raw.MutantsFlaky,
		Skipped:         raw.MutantsSkipped,
		Tested:          raw.MutantsKilled + raw.MutantsLived,
		MatchedFiles:    *raw.Verdict.MatchedFiles,
	}
	for _, fs := range mr.Files {
		mr.Totals.OutOfDiffSkipped += fs.Counts.OutOfDiffSkipped
	}
	mr.Totals.InScope = mr.Totals.TotalDiscovered - mr.Totals.OutOfDiffSkipped
	mr.Efficacy = pct(mr.Totals.Killed, mr.Totals.Killed+mr.Totals.Lived)
	mr.Coverage = pct(mr.Totals.Killed+mr.Totals.Lived, mr.Totals.InScope)
	switch {
	case mr.Totals.MatchedFiles == 0 && mr.Totals.InScope == 0:
		mr.Status = StatusNothingToMutate
	case mr.Totals.Killed+mr.Totals.Lived == 0:
		mr.Status = StatusNotMeasured
	default:
		mr.Status = StatusCompleted
	}
}

func diffFileNames(d *rawDiff) []string {
	if d == nil {
		return nil
	}
	out := make([]string, 0, len(d.Files))
	for _, f := range d.Files {
		out = append(out, f.FileName)
	}
	return out
}

// safeRelPath accepts only relative, clean, slash-separated paths that stay
// inside the module: no absolute, drive, backslash, dot, dot-dot, empty or
// control-character segments (they are all escape or injection vectors).
func safeRelPath(p string) error {
	if p == "" {
		return fmt.Errorf("path is not module-relative: %q", p)
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return fmt.Errorf("path contains control characters: %q", p)
		}
	}
	if strings.ContainsRune(p, '\\') {
		return fmt.Errorf("path contains a backslash: %q", p)
	}
	if strings.HasPrefix(p, "/") || filepath.IsAbs(p) {
		return fmt.Errorf("path is not module-relative: %q", p)
	}
	if len(p) >= 2 && p[1] == ':' && p[0] >= 'A' && p[0] <= 'Z' || len(p) >= 2 && p[1] == ':' && p[0] >= 'a' && p[0] <= 'z' {
		return fmt.Errorf("path has a drive prefix: %q", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("path is not clean or escapes the module: %q", p)
		}
	}
	return nil
}

// hasControlChars reports whether s contains any Unicode control character.
func hasControlChars(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// pct returns 100*num/den, or nil for a zero denominator (never 0%: an
// undefined ratio must not read as a measured failure).
func pct(num, den int) *float64 {
	if den == 0 {
		return nil
	}
	v := 100 * float64(num) / float64(den)
	return &v
}

// Aggregate folds module results into the report totals, file list and
// hotspot list, computes the weighted efficacy (numerators and denominators
// are summed — percentages are never averaged), and derives the report
// status and exit code from minEfficacy.
func Aggregate(rep *Report, minEfficacy float64) {
	foldModules(rep)
	anyNotMeasured := false
	for _, m := range rep.Modules {
		if m.Status == StatusNotMeasured ||
			(m.Status != StatusError && m.Status != StatusIncomplete &&
				m.Totals.Killed+m.Totals.Lived == 0 && m.Totals.InScope > 0) {
			anyNotMeasured = true
		}
	}
	rep.Efficacy = pct(rep.Totals.Killed, rep.Totals.Killed+rep.Totals.Lived)
	rep.Coverage = pct(rep.Totals.Killed+rep.Totals.Lived, rep.Totals.InScope)
	allNothing := true
	for _, m := range rep.Modules {
		if m.Status != StatusNothingToMutate {
			allNothing = false
			break
		}
	}
	rep.Status, rep.ExitCode = aggregateVerdict(allNothing, anyNotMeasured, rep.Totals, rep.Efficacy, minEfficacy)
}

// foldModules sums judged module results into the report totals and collects
// the sorted file list and hotspots. Unjudged placeholder modules
// (incomplete/error) contribute nothing but stay listed in rep.Modules.
func foldModules(rep *Report) {
	rep.Files = []FileSummary{}
	rep.Hotspots = []Hotspot{}
	rep.Totals = Counts{}
	for _, m := range rep.Modules {
		if m.Status == StatusIncomplete || m.Status == StatusError {
			continue
		}
		rep.Totals.TotalDiscovered += m.Totals.TotalDiscovered
		rep.Totals.InScope += m.Totals.InScope
		rep.Totals.OutOfDiffSkipped += m.Totals.OutOfDiffSkipped
		rep.Totals.Killed += m.Totals.Killed
		rep.Totals.Lived += m.Totals.Lived
		rep.Totals.NotCovered += m.Totals.NotCovered
		rep.Totals.NotViable += m.Totals.NotViable
		rep.Totals.TimedOut += m.Totals.TimedOut
		rep.Totals.RunTimedOut += m.Totals.RunTimedOut
		rep.Totals.Errored += m.Totals.Errored
		rep.Totals.Flaky += m.Totals.Flaky
		rep.Totals.Skipped += m.Totals.Skipped
		rep.Totals.Tested += m.Totals.Tested
		rep.Totals.MatchedFiles += m.Totals.MatchedFiles
		rep.Files = append(rep.Files, m.Files...)
		rep.Hotspots = append(rep.Hotspots, m.Hotspots...)
	}
	rep.Files = sortFileSummaries(rep.Files)
	sortHotspots(rep.Hotspots)
}

// aggregateVerdict derives status and exit code. A module whose threshold is
// unmeasurable (not-measured or zero K+L with in-scope mutants) fails closed
// under a positive --min-efficacy; it can never be masked by another
// completed module.
func aggregateVerdict(allNothing, anyNotMeasured bool, totals Counts, efficacy *float64, minEfficacy float64) (string, int) {
	switch {
	case allNothing:
		return StatusNothingToMutate, 0
	case minEfficacy > 0 && (anyNotMeasured || totals.Killed+totals.Lived == 0):
		return StatusNotMeasured, 2
	case totals.Killed+totals.Lived == 0:
		return StatusNotMeasured, 0
	case minEfficacy > 0:
		if efficacy == nil || math.IsNaN(*efficacy) || *efficacy < minEfficacy {
			return StatusCompleted, 1
		}
		return StatusCompleted, 0
	default:
		return StatusCompleted, 0
	}
}

// sortFileSummaries orders scored files (killed+lived > 0) by ascending
// efficacy then module/file; unmeasured files follow after scored ones.
func sortFileSummaries(files []FileSummary) []FileSummary {
	scored := func(f FileSummary) bool { return f.Counts.Killed+f.Counts.Lived > 0 }
	sort.SliceStable(files, func(i, j int) bool {
		a, b := files[i], files[j]
		if scored(a) != scored(b) {
			return scored(a)
		}
		if scored(a) {
			ea, eb := math.Inf(1), math.Inf(1)
			if a.Efficacy != nil {
				ea = *a.Efficacy
			}
			if b.Efficacy != nil {
				eb = *b.Efficacy
			}
			if ea != eb {
				return ea < eb
			}
		}
		if a.Module != b.Module {
			return a.Module < b.Module
		}
		return a.File < b.File
	})
	return files
}

// hotspotStatusRank orders LIVED before NOT COVERED at the same location.
func hotspotStatusRank(s string) int {
	if s == statusLived {
		return 0
	}
	return 1
}

// sortHotspots gives the hotspot list a deterministic total order:
// module, file, line, status, mutator, mutant ID.
func sortHotspots(hotspots []Hotspot) {
	sort.SliceStable(hotspots, func(i, j int) bool {
		a, b := hotspots[i], hotspots[j]
		if a.Module != b.Module {
			return a.Module < b.Module
		}
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		ra, rb := hotspotStatusRank(a.Status), hotspotStatusRank(b.Status)
		if ra != rb {
			return ra < rb
		}
		if a.Mutator != b.Mutator {
			return a.Mutator < b.Mutator
		}
		return a.MutantID < b.MutantID
	})
}

// Render renders the report in the requested format. json keeps every
// hotspot; compact formats (text, markdown, summary, agent) cap hotspots at
// MaxCompactHotspots and state the omitted count, and sanitize every
// report-derived string.
func Render(rep *Report, format string) (string, error) {
	if format == "json" {
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return "", err
		}
		return string(data) + "\n", nil
	}
	switch format {
	case "text", "markdown", "summary", "agent":
		return renderCompact(rep, format), nil
	default:
		return "", fmt.Errorf("invalid --format %q (want text, json, markdown, summary or agent)", format)
	}
}

// efficacyLabel renders a ratio as a percentage or the explicit
// "not measured" sentinel for a zero denominator.
func efficacyLabel(v *float64) string {
	if v == nil {
		return "not measured"
	}
	return fmt.Sprintf("%.2f%%", *v)
}

// sanitizeLine collapses control characters and whitespace runs so raw
// report fields (paths, mutators, reasons) can never inject or spoof lines
// in the line-oriented compact formats, and defangs header-like tokens the
// same way the shared report renderer does.
func sanitizeLine(s string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	return strings.NewReplacer(
		"STATUS:", "STATUS_",
		"FINDINGS (", "FINDINGS_ (",
		"ERRORS (", "ERRORS_ (",
		"HINTS:", "HINTS_",
		"RULE:", "RULE_",
	).Replace(cleaned)
}

// renderCompact renders the line-oriented formats. The agent format leads
// with a STATUS: PASS|FAIL header derived from the effective exit code.
func renderCompact(rep *Report, format string) string {
	verdict := "PASS"
	if rep.ExitCode != 0 {
		verdict = "FAIL"
	}
	hotspots := rep.Hotspots
	omitted := 0
	if len(hotspots) > MaxCompactHotspots {
		omitted = len(hotspots) - MaxCompactHotspots
		hotspots = hotspots[:MaxCompactHotspots]
	}
	lines := []string{
		fmt.Sprintf("mutation report — status: %s", sanitizeLine(rep.Status)),
		fmt.Sprintf("efficacy: %s  coverage: %s", efficacyLabel(rep.Efficacy), efficacyLabel(rep.Coverage)),
		fmt.Sprintf("totals: total %d, in scope %d, killed %d, lived %d, not covered %d, out-of-diff skipped %d (matched files %d)",
			rep.Totals.TotalDiscovered, rep.Totals.InScope, rep.Totals.Killed, rep.Totals.Lived,
			rep.Totals.NotCovered, rep.Totals.OutOfDiffSkipped, rep.Totals.MatchedFiles),
	}
	if rep.Reason != "" {
		lines = append(lines, "reason: "+sanitizeLine(rep.Reason))
	}
	if rep.Caveat != "" {
		lines = append(lines, "caveat: "+sanitizeLine(rep.Caveat))
	}
	if len(hotspots) > 0 {
		lines = append(lines, fmt.Sprintf("hotspots (%d):", len(rep.Hotspots)))
		for _, h := range hotspots {
			lines = append(lines, fmt.Sprintf("  %s %s:%d %s [%s]",
				sanitizeLine(h.Status), sanitizeLine(h.File), h.Line,
				sanitizeLine(h.Mutator), sanitizeLine(h.Module)))
		}
		if omitted > 0 {
			lines = append(lines, fmt.Sprintf("  (%d omitted)", omitted))
		}
	}
	if format == "agent" {
		lines = append([]string{fmt.Sprintf("STATUS: %s | cmd=mutate | exit=%d", verdict, rep.ExitCode)}, lines...)
	}
	switch format {
	case "markdown":
		out := make([]string, 0, len(lines)+2)
		out = append(out, "# gek mutate", "")
		for _, l := range lines {
			out = append(out, "- "+l)
		}
		return strings.Join(out, "\n") + "\n"
	case "summary":
		return strings.Join(lines, "; ") + "\n"
	default:
		return strings.Join(lines, "\n") + "\n"
	}
}
