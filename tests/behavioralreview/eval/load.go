package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	br "github.com/trems/go-engineering-kit/tests/behavioralreview"
)

type loadedBlindItem struct {
	Input           br.BlindReviewInput
	InputDigest     string
	InputMode       string
	TaskDigest      string
	DiffDigest      string
	SourceDigest    string
	CommandsDigest  string
	CanonicalDigest string
}

type loadedBlindExport struct {
	Index br.BlindIndex
	Items map[string]loadedBlindItem
}

func loadGraderKey(path string) (br.GraderKey, bool, error) {
	if strings.TrimSpace(path) == "" {
		return br.GraderKey{}, false, errors.New("grader key path is required")
	}
	data, err := readRegularFile(path)
	if err != nil {
		return br.GraderKey{}, false, fmt.Errorf("read grader key: %w", err)
	}
	var key br.GraderKey
	if err := decodeStrictJSON(data, &key); err != nil {
		return br.GraderKey{}, false, fmt.Errorf("decode grader key %s: %w", path, err)
	}
	hasSeed := jsonHasNonNullKey(data, "seed")
	if key.SchemaVersion != br.BlindExportSchemaVersion {
		return br.GraderKey{}, false, fmt.Errorf("grader key schema_version %q must be %q", key.SchemaVersion, br.BlindExportSchemaVersion)
	}
	if key.GraderVersion != br.GraderVersion {
		return br.GraderKey{}, false, fmt.Errorf("grader key grader_version %q must be %q", key.GraderVersion, br.GraderVersion)
	}
	if key.CorpusSchemaVersion != br.CorpusSchemaVersion {
		return br.GraderKey{}, false, fmt.Errorf("grader key corpus_schema_version %q must be %q", key.CorpusSchemaVersion, br.CorpusSchemaVersion)
	}
	if len(key.ReviewItems) == 0 {
		return br.GraderKey{}, false, errors.New("grader key contains no review_items")
	}
	seenIDs := make(map[string]bool, len(key.ReviewItems))
	seenCanon := make(map[string]bool, len(key.ReviewItems))
	for _, item := range key.ReviewItems {
		if strings.TrimSpace(item.ItemID) == "" {
			return br.GraderKey{}, false, errors.New("grader key review item has empty item_id")
		}
		if strings.TrimSpace(item.CaseID) == "" || strings.TrimSpace(item.VariantID) == "" {
			return br.GraderKey{}, false, fmt.Errorf("grader key item %s missing case_id or variant_id", item.ItemID)
		}
		if seenIDs[item.ItemID] {
			return br.GraderKey{}, false, fmt.Errorf("grader key has duplicate item_id %s", item.ItemID)
		}
		seenIDs[item.ItemID] = true
		canon := CanonicalItemKey(item.CaseID, item.VariantID)
		if seenCanon[canon] {
			return br.GraderKey{}, false, fmt.Errorf("grader key has duplicate canonical item %s", canon)
		}
		seenCanon[canon] = true
		if _, err := NormalizeInputMode(item.InputMode); err != nil {
			return br.GraderKey{}, false, fmt.Errorf("grader key item %s (%s): %w", item.ItemID, canon, err)
		}
		if !isValidExpectedVerdict(item.ExpectedVerdict) {
			return br.GraderKey{}, false, fmt.Errorf("grader key item %s (%s): invalid expected_verdict %q", item.ItemID, canon, item.ExpectedVerdict)
		}
	}
	return key, hasSeed, nil
}

func jsonHasNonNullKey(data []byte, key string) bool {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	val, ok := raw[key]
	if !ok {
		return false
	}
	trimmed := strings.TrimSpace(string(val))
	return trimmed != "" && trimmed != "null"
}

func loadRunMetadata(runDir string) (RunMetadata, error) {
	if strings.TrimSpace(runDir) == "" {
		return RunMetadata{}, errors.New("run directory is required")
	}
	fi, err := os.Lstat(runDir)
	if err != nil {
		return RunMetadata{}, fmt.Errorf("run directory: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return RunMetadata{}, fmt.Errorf("run directory must be a non-symlink directory: %s", runDir)
	}
	_, data, err := readConfinedRegularFile(runDir, "run.json")
	if err != nil {
		return RunMetadata{}, fmt.Errorf("read run.json: %w", err)
	}
	var meta RunMetadata
	if err := decodeStrictJSON(data, &meta); err != nil {
		return RunMetadata{}, fmt.Errorf("decode run.json: %w", err)
	}
	if meta.SchemaVersion != EvalSchemaVersion {
		return RunMetadata{}, fmt.Errorf("run.json schema_version %q must be %q", meta.SchemaVersion, EvalSchemaVersion)
	}
	if strings.TrimSpace(meta.RunID) == "" {
		return RunMetadata{}, errors.New("run.json run_id must be non-empty")
	}
	if meta.ExpectedAttempts < 1 {
		return RunMetadata{}, fmt.Errorf("run.json expected_attempts %d must be >= 1", meta.ExpectedAttempts)
	}
	return meta, nil
}

func loadResultsFile(runDir string, meta RunMetadata) (ResultsFile, error) {
	rel := meta.ResultsFile
	if strings.TrimSpace(rel) == "" {
		rel = "results.json"
	}
	_, data, err := readConfinedRegularFile(runDir, rel)
	if err != nil {
		return ResultsFile{}, fmt.Errorf("read results file %q: %w", rel, err)
	}
	var rf ResultsFile
	if err := decodeStrictJSON(data, &rf); err != nil {
		return ResultsFile{}, fmt.Errorf("decode results file %q: %w", rel, err)
	}
	if rf.SchemaVersion != EvalSchemaVersion {
		return ResultsFile{}, fmt.Errorf("results file schema_version %q must be %q", rf.SchemaVersion, EvalSchemaVersion)
	}
	if rf.RunID != meta.RunID {
		return ResultsFile{}, fmt.Errorf("results file run_id %q does not match run.json run_id %q", rf.RunID, meta.RunID)
	}
	return rf, nil
}

func loadOptionalJudgments(runDir string, meta RunMetadata, overridePath string) (RubricJudgmentFile, bool, error) {
	var data []byte
	var src string
	switch {
	case strings.TrimSpace(overridePath) != "":
		var err error
		data, err = readRegularFile(overridePath)
		if err != nil {
			return RubricJudgmentFile{}, false, fmt.Errorf("read judgments %s: %w", overridePath, err)
		}
		src = overridePath
	case strings.TrimSpace(meta.JudgmentsFile) != "":
		var err error
		_, data, err = readConfinedRegularFile(runDir, meta.JudgmentsFile)
		if err != nil {
			return RubricJudgmentFile{}, false, fmt.Errorf("read judgments %s: %w", meta.JudgmentsFile, err)
		}
		src = meta.JudgmentsFile
	default:
		defaultPath := filepath.Join(runDir, "rubric_judgments.json")
		if _, err := os.Lstat(defaultPath); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return RubricJudgmentFile{}, false, nil
			}
			return RubricJudgmentFile{}, false, fmt.Errorf("stat default rubric_judgments.json: %w", err)
		}
		var err error
		_, data, err = readConfinedRegularFile(runDir, "rubric_judgments.json")
		if err != nil {
			return RubricJudgmentFile{}, false, fmt.Errorf("read default rubric_judgments.json: %w", err)
		}
		src = "rubric_judgments.json"
	}

	var jf RubricJudgmentFile
	if err := decodeStrictJSON(data, &jf); err != nil {
		return RubricJudgmentFile{}, false, fmt.Errorf("decode judgments %s: %w", src, err)
	}
	if jf.SchemaVersion != EvalSchemaVersion {
		return RubricJudgmentFile{}, false, fmt.Errorf("judgments %s schema_version %q must be %q", src, jf.SchemaVersion, EvalSchemaVersion)
	}
	return jf, true, nil
}

func loadBlindExport(blindDir string) (loadedBlindExport, error) {
	fi, err := os.Lstat(blindDir)
	if err != nil {
		return loadedBlindExport{}, fmt.Errorf("blind directory: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return loadedBlindExport{}, fmt.Errorf("blind directory must be a non-symlink directory: %s", blindDir)
	}
	_, idxBytes, err := readConfinedRegularFile(blindDir, "index.json")
	if err != nil {
		return loadedBlindExport{}, fmt.Errorf("read blind index.json: %w", err)
	}
	var idx br.BlindIndex
	if err := decodeStrictJSON(idxBytes, &idx); err != nil {
		return loadedBlindExport{}, fmt.Errorf("decode blind index.json: %w", err)
	}
	if idx.SchemaVersion != br.BlindExportSchemaVersion {
		return loadedBlindExport{}, fmt.Errorf("blind index schema_version %q must be %q", idx.SchemaVersion, br.BlindExportSchemaVersion)
	}
	items := make(map[string]loadedBlindItem, len(idx.ReviewIDs))
	for _, id := range idx.ReviewIDs {
		if strings.TrimSpace(id) == "" || id != filepath.Base(id) || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
			return loadedBlindExport{}, fmt.Errorf("blind index contains unsafe review_id %q", id)
		}
		if _, dup := items[id]; dup {
			return loadedBlindExport{}, fmt.Errorf("blind index contains duplicate review_id %q", id)
		}
		rel := filepath.Join("review", id+".json")
		_, raw, err := readConfinedRegularFile(blindDir, rel)
		if err != nil {
			return loadedBlindExport{}, fmt.Errorf("read blind item %s: %w", id, err)
		}
		var inp br.BlindReviewInput
		if err := decodeStrictJSON(raw, &inp); err != nil {
			return loadedBlindExport{}, fmt.Errorf("decode blind item %s: %w", id, err)
		}
		if inp.ItemID != id {
			return loadedBlindExport{}, fmt.Errorf("blind item %s has mismatched item_id %q", id, inp.ItemID)
		}
		mode, err := NormalizeInputMode(inp.InputMode)
		if err != nil {
			return loadedBlindExport{}, fmt.Errorf("blind item %s: %w", id, err)
		}
		srcDig, cmdDig, canonDig := ComputeCanonicalBlindInputDigest(inp)
		items[id] = loadedBlindItem{
			Input:           inp,
			InputDigest:     SHA256Hex(raw),
			InputMode:       mode,
			TaskDigest:      SHA256Hex([]byte(inp.TaskContract)),
			DiffDigest:      SHA256Hex([]byte(inp.Diff)),
			SourceDigest:    srcDig,
			CommandsDigest:  cmdDig,
			CanonicalDigest: canonDig,
		}
	}
	return loadedBlindExport{Index: idx, Items: items}, nil
}

func isValidExpectedVerdict(v string) bool {
	switch v {
	case br.VerdictRequestChanges, br.VerdictAccept, br.VerdictInsufficientEvidence:
		return true
	default:
		return false
	}
}

func isValidRecordedVerdict(v string) bool {
	return isValidExpectedVerdict(v) || v == VerdictUnknown
}
