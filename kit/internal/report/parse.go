package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type golangciIssue struct {
	FromLinter string `json:"FromLinter"`
	Text       string `json:"Text"`
	Severity   string `json:"Severity"`
	Pos        struct {
		Filename string `json:"Filename"`
		Line     int    `json:"Line"`
		Column   int    `json:"Column"`
	} `json:"Pos"`
}

type golangciReport struct {
	Error string `json:"Error"`
}

// decodeJSONObject decodes a single strict JSON object, rejecting trailing
// tokens and duplicate object keys at any nesting level. Empty input is an error.
func decodeJSONObject(data []byte, what string) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("%s: empty JSON output", what)
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("%s: expected JSON object", what)
	}
	if err := rejectDuplicateJSONKeys(trimmed, what); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("%s: invalid JSON: %w", what, err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("%s: trailing data after JSON object", what)
		}
		return nil, fmt.Errorf("%s: trailing data after JSON object: %w", what, err)
	}
	if obj == nil {
		return nil, fmt.Errorf("%s: expected JSON object", what)
	}
	return obj, nil
}

// rejectDuplicateJSONKeys walks the full token stream so Go's map decoding
// cannot silently overwrite an earlier duplicate key (e.g. two "Report" keys).
func rejectDuplicateJSONKeys(data []byte, what string) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%s: invalid JSON: %w", what, err)
	}
	if err := checkUniqueJSONValue(dec, tok, what); err != nil {
		return err
	}
	if tok, err := dec.Token(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("%s: trailing data after JSON object (unexpected %v)", what, tok)
		}
		return fmt.Errorf("%s: trailing data after JSON object: %w", what, err)
	}
	return nil
}

// checkUniqueJSONValue verifies that no object in the value's subtree
// repeats a key (case-insensitively, like encoding/json).
func checkUniqueJSONValue(dec *json.Decoder, first json.Token, what string) error {
	delim, ok := first.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		return checkUniqueJSONObject(dec, what)
	case '[':
		return checkUniqueJSONArray(dec, what)
	}
	return nil
}

// checkUniqueJSONObject walks one object's key/value pairs.
func checkUniqueJSONObject(dec *json.Decoder, what string) error {
	seen := map[string]bool{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("%s: invalid JSON: %w", what, err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return fmt.Errorf("%s: invalid JSON object key", what)
		}
		normKey := canonicalFoldKey(key)
		if seen[normKey] {
			return fmt.Errorf("%s: duplicate JSON key %q", what, key)
		}
		seen[normKey] = true
		valTok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("%s: invalid JSON: %w", what, err)
		}
		if err := checkUniqueJSONValue(dec, valTok, what); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%s: invalid JSON: %w", what, err)
	}
	return nil
}

// checkUniqueJSONArray walks one array's elements.
func checkUniqueJSONArray(dec *json.Decoder, what string) error {
	for dec.More() {
		elemTok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("%s: invalid JSON: %w", what, err)
		}
		if err := checkUniqueJSONValue(dec, elemTok, what); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%s: invalid JSON: %w", what, err)
	}
	return nil
}

// canonicalFoldKey maps each rune to the minimum rune in its unicode.SimpleFold
// cycle, matching encoding/json's EqualFold key matching (e.g. U+017F 'ſ' == 's').
func canonicalFoldKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		minR := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < minR {
				minR = f
			}
		}
		b.WriteRune(minR)
	}
	return b.String()
}

// ParseGolangciJSONStrict validates a complete golangci-lint JSON document and
// checks it against the process exit code. It never falls back to text parsing.
func ParseGolangciJSONStrict(data []byte, exitCode int) ([]Finding, error) {
	obj, err := decodeJSONObject(data, "golangci-lint JSON")
	if err != nil {
		return nil, err
	}
	if rawReport, ok := obj["Report"]; ok && !bytes.Equal(bytes.TrimSpace(rawReport), []byte("null")) {
		var rep golangciReport
		if err := json.Unmarshal(rawReport, &rep); err != nil {
			return nil, fmt.Errorf("golangci-lint JSON: invalid Report: %w", err)
		}
		if strings.TrimSpace(rep.Error) != "" {
			return nil, fmt.Errorf("golangci-lint report error: %s", rep.Error)
		}
	}
	rawIssues, ok := obj["Issues"]
	if !ok {
		return nil, errors.New("golangci-lint JSON: missing Issues key")
	}
	issuesRaw := bytes.TrimSpace(rawIssues)
	var issues []golangciIssue
	if !bytes.Equal(issuesRaw, []byte("null")) {
		if len(issuesRaw) == 0 || issuesRaw[0] != '[' {
			return nil, errors.New("golangci-lint JSON: Issues must be an array or null")
		}
		if err := json.Unmarshal(issuesRaw, &issues); err != nil {
			return nil, fmt.Errorf("golangci-lint JSON: invalid Issues: %w", err)
		}
	}
	out := make([]Finding, 0, len(issues))
	for i, issue := range issues {
		if issue.FromLinter == "typecheck" {
			return nil, fmt.Errorf("golangci-lint typecheck error: %s", strings.TrimSpace(issue.Text))
		}
		switch {
		case strings.TrimSpace(issue.FromLinter) == "":
			return nil, fmt.Errorf("golangci-lint JSON: issue %d missing FromLinter", i)
		case strings.TrimSpace(issue.Text) == "":
			return nil, fmt.Errorf("golangci-lint JSON: issue %d (%s) missing Text", i, issue.FromLinter)
		case strings.TrimSpace(issue.Pos.Filename) == "":
			return nil, fmt.Errorf("golangci-lint JSON: issue %d (%s) missing Pos.Filename", i, issue.FromLinter)
		case issue.Pos.Line <= 0:
			return nil, fmt.Errorf("golangci-lint JSON: issue %d (%s) invalid Pos.Line %d", i, issue.FromLinter, issue.Pos.Line)
		case issue.Pos.Column < 0:
			return nil, fmt.Errorf("golangci-lint JSON: issue %d (%s) invalid Pos.Column %d", i, issue.FromLinter, issue.Pos.Column)
		}
		out = append(out, Finding{
			Tool:         "golangci-lint",
			Rule:         issue.FromLinter,
			ToolSeverity: issue.Severity,
			File:         issue.Pos.Filename,
			Line:         issue.Pos.Line,
			Column:       issue.Pos.Column,
			Message:      issue.Text,
		})
	}
	if exitCode != 0 && exitCode != 1 {
		return nil, fmt.Errorf("golangci-lint: unexpected exit code %d", exitCode)
	}
	if exitCode == 0 && len(out) > 0 {
		return nil, fmt.Errorf("golangci-lint exited 0 with %d issues", len(out))
	}
	if exitCode == 1 && len(out) == 0 {
		return nil, errors.New("golangci-lint exited 1 with no issues")
	}
	return out, nil
}

// ParseArchcheckJSONStrict validates a complete archcheck -json document.
// Any analyzer error object or malformed diagnostic is returned as an error.
func ParseArchcheckJSONStrict(data []byte) ([]Finding, error) {
	obj, err := decodeJSONObject(data, "archcheck JSON")
	if err != nil {
		return nil, err
	}
	pkgs := make([]string, 0, len(obj))
	for pkg := range obj {
		pkgs = append(pkgs, pkg)
	}
	sort.Strings(pkgs)
	var out []Finding
	for _, pkg := range pkgs {
		findings, err := parseArchcheckPackage(pkg, obj[pkg])
		if err != nil {
			return nil, err
		}
		out = append(out, findings...)
	}
	return out, nil
}

// parseArchcheckPackage parses one package's analyzer map, in sorted
// analyzer order.
func parseArchcheckPackage(pkg string, rawPkg json.RawMessage) ([]Finding, error) {
	pkgObj, err := decodeJSONObject(rawPkg, "archcheck JSON package "+pkg)
	if err != nil {
		return nil, err
	}
	analyzers := make([]string, 0, len(pkgObj))
	for a := range pkgObj {
		analyzers = append(analyzers, a)
	}
	sort.Strings(analyzers)
	var out []Finding
	for _, analyzer := range analyzers {
		findings, err := parseArchcheckAnalyzer(pkg, analyzer, pkgObj[analyzer])
		if err != nil {
			return nil, err
		}
		out = append(out, findings...)
	}
	return out, nil
}

// parseArchcheckAnalyzer parses one analyzer's value: either an error object
// (fail closed) or an array of diagnostics.
func parseArchcheckAnalyzer(pkg, analyzer string, rawValue json.RawMessage) ([]Finding, error) {
	raw := bytes.TrimSpace(rawValue)
	if len(raw) == 0 {
		return nil, fmt.Errorf("archcheck %s/%s: empty value", pkg, analyzer)
	}
	switch raw[0] {
	case '{':
		var e struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(raw, &e); err != nil {
			return nil, fmt.Errorf("archcheck %s/%s: invalid analyzer object: %w", pkg, analyzer, err)
		}
		if strings.TrimSpace(e.Error) == "" {
			return nil, fmt.Errorf("archcheck %s/%s: unexpected analyzer object without error", pkg, analyzer)
		}
		return nil, fmt.Errorf("archcheck %s/%s: %s", pkg, analyzer, e.Error)
	case '[':
		return parseArchcheckDiags(pkg, analyzer, raw)
	default:
		return nil, fmt.Errorf("archcheck %s/%s: unexpected value", pkg, analyzer)
	}
}

func parseArchcheckDiags(pkg, analyzer string, raw []byte) ([]Finding, error) {
	var diags []json.RawMessage
	if err := json.Unmarshal(raw, &diags); err != nil {
		return nil, fmt.Errorf("archcheck %s/%s: invalid diagnostics: %w", pkg, analyzer, err)
	}
	var out []Finding
	for i, rawDiag := range diags {
		d := bytes.TrimSpace(rawDiag)
		if len(d) == 0 || d[0] != '{' {
			return nil, fmt.Errorf("archcheck %s/%s: diagnostic %d is not an object", pkg, analyzer, i)
		}
		var diag struct {
			Posn    string `json:"posn"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(d, &diag); err != nil {
			return nil, fmt.Errorf("archcheck %s/%s: invalid diagnostic %d: %w", pkg, analyzer, i, err)
		}
		finding, err := parseArchcheckDiag(diag.Posn, diag.Message)
		if err != nil {
			return nil, fmt.Errorf("archcheck %s/%s diagnostic %d: %w", pkg, analyzer, i, err)
		}
		out = append(out, finding)
	}
	return out, nil
}

func parseArchcheckDiag(posn, message string) (Finding, error) {
	file, line, col, err := parseArchPosn(posn)
	if err != nil {
		return Finding{}, err
	}
	baseRule, rest, tagged, rule, err := parseArchMessage(message)
	if err != nil {
		return Finding{}, err
	}
	return Finding{
		Tool:           "archcheck",
		Rule:           rule,
		BaseRule:       baseRule,
		TaggedSeverity: tagged,
		File:           file,
		Line:           line,
		Column:         col,
		Message:        rest,
	}, nil
}

// parseArchPosn splits file:line or file:line:col from the right so paths with
// colons (for example Windows drive letters) are preserved.
func parseArchPosn(posn string) (string, int, int, error) {
	s := strings.TrimSpace(posn)
	if s == "" {
		return "", 0, 0, errors.New("empty posn")
	}
	last := strings.LastIndex(s, ":")
	if last <= 0 || last == len(s)-1 {
		return "", 0, 0, fmt.Errorf("invalid posn %q", posn)
	}
	n1, err := strconv.Atoi(s[last+1:])
	if err != nil {
		return "", 0, 0, fmt.Errorf("invalid posn %q", posn)
	}
	rest := s[:last]
	if prev := strings.LastIndex(rest, ":"); prev > 0 {
		if n2, err2 := strconv.Atoi(rest[prev+1:]); err2 == nil {
			file := rest[:prev]
			if file == "" || n2 <= 0 || n1 <= 0 {
				return "", 0, 0, fmt.Errorf("invalid posn %q", posn)
			}
			return file, n2, n1, nil
		}
	}
	if rest == "" || n1 <= 0 {
		return "", 0, 0, fmt.Errorf("invalid posn %q", posn)
	}
	return rest, n1, 0, nil
}

var (
	archMsgRe      = regexp.MustCompile(`\[(ARCH\d{3})\](.*)$`)
	textLineRe     = regexp.MustCompile(`^(.+?):(\d+)(?::(\d+))?: (.+?) \(([^()\s]+)\)\s*$`)
	archLineRe     = regexp.MustCompile(`^(.+?):(\d+)(?::(\d+))?: \[(ARCH\d{3})\](.*)$`)
	archTagRe      = regexp.MustCompile(`^\s*\[(blocking|advisory|audit)\]\s*(.*)$`)
	archBoundaryRe = regexp.MustCompile(`^domainboundary\s+\(([^)]+)\)\s*:`)
)

func parseArchMessage(message string) (baseRule, rest, tagged, rule string, err error) {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return "", "", "", "", errors.New("empty message")
	}
	m := archMsgRe.FindStringSubmatch(trimmed)
	if m == nil {
		return "", "", "", "", fmt.Errorf("message missing [ARCHxxx] rule tag: %q", message)
	}
	baseRule = m[1]
	rest = strings.TrimSpace(m[2])
	if tm := archTagRe.FindStringSubmatch(rest); tm != nil {
		tagged = tm[1]
		rest = strings.TrimSpace(tm[2])
	}
	if rest == "" {
		return "", "", "", "", fmt.Errorf("empty diagnostic message after [%s]: %q", baseRule, message)
	}
	rule = baseRule
	if baseRule == "ARCH004" {
		if bm := archBoundaryRe.FindStringSubmatch(rest); bm != nil {
			rule = "ARCH004:" + bm[1]
		}
	}
	return baseRule, rest, tagged, rule, nil
}

// ParseGolangciText parses golangci-lint text output, handling both
// file:line:col: msg (linter) and columnless file:line: msg (linter).
func ParseGolangciText(data []byte) []Finding {
	var out []Finding
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" || line[0] == ' ' || line[0] == '\t' {
			continue
		}
		m := textLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ln := atoiOrZero(m[2])
		col := atoiOrZero(m[3])
		out = append(out, Finding{
			Tool:    "golangci-lint",
			Rule:    m[5],
			File:    m[1],
			Line:    ln,
			Column:  col,
			Message: m[4],
		})
	}
	return out
}

// ParseArchcheckText parses archcheck diagnostics, extracting optional
// severity tags and domainboundary (<name>) into qualified rule IDs.
func ParseArchcheckText(data []byte) []Finding {
	var out []Finding
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimRight(raw, "\r")
		m := archLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ln := atoiOrZero(m[2])
		col := atoiOrZero(m[3])
		baseRule := m[4]
		_, rest, tagged, rule, _ := parseArchMessage("[" + baseRule + "]" + m[5])
		out = append(out, Finding{
			Tool:           "archcheck",
			Rule:           rule,
			BaseRule:       baseRule,
			TaggedSeverity: tagged,
			File:           m[1],
			Line:           ln,
			Column:         col,
			Message:        rest,
		})
	}
	return out
}

func atoiOrZero(s string) int {
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}
