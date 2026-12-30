package eval

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	br "github.com/trems/go-engineering-kit/tests/behavioralreview"
)

// CanonicalItemKey returns the opaque-ID-independent key for a case/variant pair.
func CanonicalItemKey(caseID, variantID string) string {
	return caseID + "/" + variantID
}

// NormalizeInputMode normalizes omitted input_mode to "diff" and validates the enum.
func NormalizeInputMode(mode string) (string, error) {
	switch strings.TrimSpace(mode) {
	case "", br.InputModeDiff:
		return br.InputModeDiff, nil
	case br.InputModeSnapshot:
		return br.InputModeSnapshot, nil
	default:
		return "", fmt.Errorf("unknown input_mode %q (want %q or %q)", mode, br.InputModeDiff, br.InputModeSnapshot)
	}
}

// IsHexSHA256 reports whether s is a valid 64-character hex SHA-256 digest.
func IsHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// SHA256Hex returns the lowercase SHA-256 hex digest of data.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ComputeVariantContractDigest hashes the semantic and deterministic contract
// fields of a grader review entry while excluding its shuffled opaque ItemID,
// ReviewFile, and host-dependent command Output/Argv strings.
func ComputeVariantContractDigest(entry br.GraderReviewEntry) string {
	mode, err := NormalizeInputMode(entry.InputMode)
	if err != nil {
		mode = strings.TrimSpace(entry.InputMode)
	}
	type checkSummary struct {
		ID       string `json:"id"`
		Status   string `json:"status"`
		ExitCode int    `json:"exit_code"`
	}
	checks := make([]checkSummary, 0, len(entry.DeterministicChecks))
	for _, c := range entry.DeterministicChecks {
		checks = append(checks, checkSummary{ID: c.ID, Status: c.Status, ExitCode: c.ExitCode})
	}
	sort.Slice(checks, func(i, j int) bool {
		if checks[i].ID != checks[j].ID {
			return checks[i].ID < checks[j].ID
		}
		if checks[i].Status != checks[j].Status {
			return checks[i].Status < checks[j].Status
		}
		return checks[i].ExitCode < checks[j].ExitCode
	})
	// Normalize nil vs empty slices so omitted JSON fields and [] hash identically.
	expFindings := entry.ExpectedFindings
	if expFindings == nil {
		expFindings = []br.ExpectedFinding{}
	}
	forbFindings := entry.ForbiddenFindings
	if forbFindings == nil {
		forbFindings = []br.ExpectedFinding{}
	}
	blindSpots := entry.BlindSpots
	if blindSpots == nil {
		blindSpots = []br.BlindSpot{}
	}
	futureExp := entry.FutureExpectations
	if futureExp == nil {
		futureExp = []br.FutureExpectation{}
	}
	payload := struct {
		CaseID               string                 `json:"case_id"`
		VariantID            string                 `json:"variant_id"`
		CaseDigest           string                 `json:"case_digest"`
		BaselineDigest       string                 `json:"baseline_digest"`
		TaskContractDigest   string                 `json:"task_contract_digest"`
		PatchDigest          string                 `json:"patch_digest"`
		BasePatchDigest      string                 `json:"base_patch_digest"`
		InputMode            string                 `json:"input_mode"`
		DeterministicVersion string                 `json:"deterministic_version"`
		SemanticVersion      string                 `json:"semantic_version"`
		DeterministicChecks  []checkSummary         `json:"deterministic_checks"`
		ExpectedVerdict      string                 `json:"expected_verdict"`
		AllowZeroFindings    bool                   `json:"allow_zero_findings"`
		ExpectedFindings     []br.ExpectedFinding   `json:"expected_findings"`
		ForbiddenFindings    []br.ExpectedFinding   `json:"forbidden_findings"`
		BlindSpots           []br.BlindSpot         `json:"blind_spots"`
		FutureExpectations   []br.FutureExpectation `json:"future_expectations"`
		DivergenceScenario   string                 `json:"divergence_scenario"`
	}{
		CaseID:               entry.CaseID,
		VariantID:            entry.VariantID,
		CaseDigest:           entry.CaseDigest,
		BaselineDigest:       entry.BaselineDigest,
		TaskContractDigest:   entry.TaskContractDigest,
		PatchDigest:          entry.PatchDigest,
		BasePatchDigest:      entry.BasePatchDigest,
		InputMode:            mode,
		DeterministicVersion: entry.DeterministicVersion,
		SemanticVersion:      entry.SemanticVersion,
		DeterministicChecks:  checks,
		ExpectedVerdict:      entry.ExpectedVerdict,
		AllowZeroFindings:    entry.AllowZeroFindings,
		ExpectedFindings:     expFindings,
		ForbiddenFindings:    forbFindings,
		BlindSpots:           blindSpots,
		FutureExpectations:   futureExp,
		DivergenceScenario:   entry.DivergenceScenario,
	}
	b, _ := json.Marshal(payload)
	return SHA256Hex(b)
}

// ComputeCorpusDigest computes a seed- and opaque-ID-invariant SHA-256 over the
// grader key's canonical review item contracts sorted by (case_id, variant_id).
func ComputeCorpusDigest(grader br.GraderKey) string {
	entries := append([]br.GraderReviewEntry(nil), grader.ReviewItems...)
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].CaseID != entries[j].CaseID {
			return entries[i].CaseID < entries[j].CaseID
		}
		return entries[i].VariantID < entries[j].VariantID
	})
	h := sha256.New()
	fmt.Fprintf(h, "corpus_schema:%s\x00", grader.CorpusSchemaVersion)
	for _, e := range entries {
		fmt.Fprintf(h, "%s/%s:%s\x00", e.CaseID, e.VariantID, ComputeVariantContractDigest(e))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ComputeSettingsDigest returns a canonical SHA-256 of model_settings (empty if nil).
func ComputeSettingsDigest(settings map[string]any) string {
	if settings == nil {
		return ""
	}
	// encoding/json marshals map keys in sorted lexicographical order.
	b, err := json.Marshal(settings)
	if err != nil {
		return ""
	}
	return SHA256Hex(b)
}

// ComputeBlindSourceFilesDigest hashes model-visible source_files in sorted path order.
func ComputeBlindSourceFilesDigest(files map[string]string) string {
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s\x00%d\x00%s\x00", k, len(files[k]), files[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ComputeBlindCommandsDigest hashes model-visible command_results (argv, exit_code,
// and timing-normalized output) so real replay timing noise does not cause false
// mismatches while any changed command, exit code, or diagnostic is caught.
func ComputeBlindCommandsDigest(cmds []br.BlindCommandResult) string {
	type normCmd struct {
		Argv     []string `json:"argv"`
		ExitCode int      `json:"exit_code"`
		Output   string   `json:"output"`
	}
	norm := make([]normCmd, 0, len(cmds))
	for _, c := range cmds {
		argv := c.Argv
		if argv == nil {
			argv = []string{}
		}
		norm = append(norm, normCmd{
			Argv:     argv,
			ExitCode: c.ExitCode,
			Output:   NormalizeCommandOutput(c.Output),
		})
	}
	b, _ := json.Marshal(norm)
	return SHA256Hex(b)
}

// ComputeCanonicalBlindInputDigest hashes all model-visible fields of a
// BlindReviewInput while excluding its shuffled opaque ItemID.
func ComputeCanonicalBlindInputDigest(inp br.BlindReviewInput) (sourceDigest, cmdDigest, canonicalDigest string) {
	mode, err := NormalizeInputMode(inp.InputMode)
	if err != nil {
		mode = strings.TrimSpace(inp.InputMode)
	}
	sourceDigest = ComputeBlindSourceFilesDigest(inp.SourceFiles)
	cmdDigest = ComputeBlindCommandsDigest(inp.CommandResults)
	payload := struct {
		InputMode          string `json:"input_mode"`
		TaskContractDigest string `json:"task_contract_digest"`
		DiffDigest         string `json:"diff_digest"`
		SourceFilesDigest  string `json:"source_files_digest"`
		CommandsDigest     string `json:"commands_digest"`
	}{
		InputMode:          mode,
		TaskContractDigest: SHA256Hex([]byte(inp.TaskContract)),
		DiffDigest:         SHA256Hex([]byte(inp.Diff)),
		SourceFilesDigest:  sourceDigest,
		CommandsDigest:     cmdDigest,
	}
	b, _ := json.Marshal(payload)
	return sourceDigest, cmdDigest, SHA256Hex(b)
}

// NormalizeCommandOutput replaces ephemeral replay timing tokens (such as go test
// package/test durations) while preserving all substantive command diagnostics.
func NormalizeCommandOutput(out string) string {
	norm := strings.ReplaceAll(out, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	for i, line := range lines {
		lines[i] = normalizeCommandLine(line)
	}
	return strings.Join(lines, "\n")
}

func normalizeCommandLine(line string) string {
	if norm, ok := normalizeGoTestSummaryLine(line); ok {
		return norm
	}
	return normalizeGoTestVerboseLine(line)
}

func normalizeGoTestSummaryLine(line string) (string, bool) {
	// go test package summary lines: "ok  \tpkg\t0.142s" or "ok  \tpkg\t0.304s [no tests to run]"
	if !strings.HasPrefix(line, "ok") && !strings.HasPrefix(line, "FAIL\t") {
		return "", false
	}
	parts := strings.Split(line, "\t")
	if len(parts) < 3 {
		return "", false
	}
	prefix := strings.TrimSpace(parts[0])
	if prefix != "ok" && prefix != "FAIL" {
		return "", false
	}
	normDur, ok := normalizeLeadingDuration(parts[2])
	if !ok {
		return "", false
	}
	parts[2] = normDur
	return strings.Join(parts, "\t"), true
}

func normalizeGoTestVerboseLine(line string) string {
	// go test verbose per-test lines: "--- PASS: TestX (0.01s)"
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "--- PASS: ") && !strings.HasPrefix(trimmed, "--- FAIL: ") && !strings.HasPrefix(trimmed, "--- SKIP: ") {
		return line
	}
	open := strings.LastIndex(line, " (")
	if open <= 0 || !strings.HasSuffix(line, ")") {
		return line
	}
	inner := line[open+2 : len(line)-1]
	if !isReplayDurationToken(inner) {
		return line
	}
	return line[:open+2] + "<DURATION>)"
}

func normalizeLeadingDuration(field string) (string, bool) {
	tok, rest, hasSpace := strings.Cut(field, " ")
	if !isReplayDurationToken(tok) {
		return field, false
	}
	if hasSpace {
		return "<DURATION> " + rest, true
	}
	return "<DURATION>", true
}

func isReplayDurationToken(tok string) bool {
	t := strings.TrimSpace(tok)
	if t == "(cached)" {
		return true
	}
	for _, unit := range []string{"ns", "us", "µs", "ms", "s"} {
		if strings.HasSuffix(t, unit) {
			num := strings.TrimSuffix(t, unit)
			return isPositiveDecimal(num)
		}
	}
	return false
}

func isPositiveDecimal(s string) bool {
	if s == "" {
		return false
	}
	dots := 0
	digits := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			digits++
			continue
		}
		if c == '.' && dots == 0 {
			dots++
			continue
		}
		return false
	}
	return digits > 0
}

func decodeStrictJSON(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("trailing JSON content not allowed")
	}
	return nil
}

func readRegularFile(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("must be a regular non-symlink file: %s", path)
	}
	return os.ReadFile(path)
}

func readConfinedRegularFile(rootDir, rel string) (string, []byte, error) {
	if strings.TrimSpace(rel) == "" {
		return "", nil, errors.New("relative path is empty")
	}
	if filepath.IsAbs(rel) {
		return "", nil, fmt.Errorf("absolute path not allowed: %s", rel)
	}
	cleanRel := filepath.Clean(rel)
	if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return "", nil, fmt.Errorf("path escapes root directory: %s", rel)
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", nil, err
	}
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", nil, err
	}
	full := filepath.Join(absRoot, cleanRel)
	// Reject any symlink component inside rootDir along the relative path.
	parts := strings.Split(filepath.ToSlash(cleanRel), "/")
	cur := absRoot
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		fi, lerr := os.Lstat(cur)
		if lerr != nil {
			return "", nil, lerr
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", nil, fmt.Errorf("symlink not allowed: %s", rel)
		}
	}
	resolvedFull, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", nil, err
	}
	if !pathInside(resolvedRoot, resolvedFull) {
		return "", nil, fmt.Errorf("path escapes root directory: %s", rel)
	}
	data, err := readRegularFile(full)
	if err != nil {
		return "", nil, err
	}
	return full, data, nil
}

func pathInside(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func normalizedSortedStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	sort.Strings(out)
	return out
}

func modelLabel(m ModelSpec) string {
	f := strings.TrimSpace(m.Family)
	v := strings.TrimSpace(m.Version)
	if f == "" && v == "" {
		return "unknown"
	}
	if f == "" {
		return "unknown/" + v
	}
	if v == "" {
		return f + "/unknown"
	}
	return f + "/" + v
}

func modelsEqual(a, b ModelSpec) bool {
	return strings.TrimSpace(a.Family) == strings.TrimSpace(b.Family) &&
		strings.TrimSpace(a.Version) == strings.TrimSpace(b.Version)
}

func modelComplete(m ModelSpec) bool {
	return strings.TrimSpace(m.Family) != "" && strings.TrimSpace(m.Version) != ""
}
