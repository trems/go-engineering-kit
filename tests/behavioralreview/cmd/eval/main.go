// Command eval scores and compares recorded offline behavioral review runs
// against blind exports and separate answer-bearing grader keys.
//
// Exit codes:
//   - 0: report produced cleanly (including comparable=false reports unless --fail-on-incomparable is set)
//   - 1: --fail-on-incomparable set and comparison is not comparable
//   - 2: invalid flags, missing/unreadable/malformed input files, or output write error
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/trems/go-engineering-kit/tests/behavioralreview/eval"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "score":
		return runScore(args[1:], stdout, stderr)
	case "compare":
		return runCompare(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "eval: unknown subcommand %q\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: eval <score|compare> [flags]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Subcommands:")
	fmt.Fprintln(w, "  score    Score one recorded offline run against its grader key")
	fmt.Fprintln(w, "  compare  Compare two recorded offline runs across skill revisions or models")
}

func runScore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("score", flag.ContinueOnError)
	fs.SetOutput(stderr)
	runDir := fs.String("run", "", "recorded run directory containing run.json, results.json, and raw/")
	graderPath := fs.String("grader", "", "answer-bearing grader key JSON produced by replay --grader-out")
	blindDir := fs.String("blind", "", "optional blind export directory for verifying input digests and modes")
	judgmentsPath := fs.String("judgments", "", "optional recorded rubric judgments JSON file")
	format := fs.String("format", "text", "output format: text or json")
	outPath := fs.String("out", "", "optional path to write report instead of stdout")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "eval score: unexpected positional arguments: %v\n", fs.Args())
		return 2
	}
	if strings.TrimSpace(*runDir) == "" || strings.TrimSpace(*graderPath) == "" {
		fmt.Fprintln(stderr, "eval score: --run and --grader are required")
		return 2
	}

	rep, err := eval.ScoreRun(eval.ScoreOptions{
		RunDir:        *runDir,
		GraderPath:    *graderPath,
		BlindDir:      *blindDir,
		JudgmentsPath: *judgmentsPath,
	})
	if err != nil {
		fmt.Fprintf(stderr, "eval score: %v\n", err)
		return 2
	}

	if err := emitReport(*format, *outPath, []string{*runDir, *graderPath, *blindDir, *judgmentsPath}, stdout, rep, eval.FormatScoreText(rep)); err != nil {
		fmt.Fprintf(stderr, "eval score: %v\n", err)
		return 2
	}
	return 0
}

func runCompare(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	beforeRun := fs.String("before-run", "", "before run directory")
	beforeGrader := fs.String("before-grader", "", "before grader key JSON")
	beforeBlind := fs.String("before-blind", "", "optional before blind export directory")
	beforeJudgments := fs.String("before-judgments", "", "optional before rubric judgments JSON")
	afterRun := fs.String("after-run", "", "after run directory")
	afterGrader := fs.String("after-grader", "", "after grader key JSON")
	afterBlind := fs.String("after-blind", "", "optional after blind export directory")
	afterJudgments := fs.String("after-judgments", "", "optional after rubric judgments JSON")
	format := fs.String("format", "text", "output format: text or json")
	outPath := fs.String("out", "", "optional path to write report instead of stdout")
	failIncomp := fs.Bool("fail-on-incomparable", false, "exit 1 when the two runs are not comparable")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "eval compare: unexpected positional arguments: %v\n", fs.Args())
		return 2
	}
	if strings.TrimSpace(*beforeRun) == "" || strings.TrimSpace(*beforeGrader) == "" ||
		strings.TrimSpace(*afterRun) == "" || strings.TrimSpace(*afterGrader) == "" {
		fmt.Fprintln(stderr, "eval compare: --before-run, --before-grader, --after-run, and --after-grader are required")
		return 2
	}

	rep, err := eval.Compare(eval.CompareOptions{
		Before: eval.ScoreOptions{
			RunDir:        *beforeRun,
			GraderPath:    *beforeGrader,
			BlindDir:      *beforeBlind,
			JudgmentsPath: *beforeJudgments,
		},
		After: eval.ScoreOptions{
			RunDir:        *afterRun,
			GraderPath:    *afterGrader,
			BlindDir:      *afterBlind,
			JudgmentsPath: *afterJudgments,
		},
	})
	if err != nil {
		fmt.Fprintf(stderr, "eval compare: %v\n", err)
		return 2
	}

	inputs := []string{*beforeRun, *beforeGrader, *beforeBlind, *beforeJudgments, *afterRun, *afterGrader, *afterBlind, *afterJudgments}
	if err := emitReport(*format, *outPath, inputs, stdout, rep, eval.FormatCompareText(rep)); err != nil {
		fmt.Fprintf(stderr, "eval compare: %v\n", err)
		return 2
	}
	if *failIncomp && !rep.Comparable {
		return 1
	}
	return 0
}

func emitReport(format, outPath string, inputPaths []string, stdout io.Writer, payload any, text string) error {
	var data []byte
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "text":
		data = []byte(text)
	case "json":
		b, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal json report: %w", err)
		}
		data = append(b, '\n')
	default:
		return fmt.Errorf("unsupported --format %q (want text or json)", format)
	}
	if strings.TrimSpace(outPath) != "" {
		if err := validateOutputPath(outPath, inputPaths); err != nil {
			return err
		}
		return writeAtomicFile(outPath, data)
	}
	_, err := stdout.Write(data)
	return err
}

func validateOutputPath(outPath string, inputPaths []string) error {
	if fi, err := os.Lstat(outPath); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return fmt.Errorf("refusing to write to non-regular or symlink target: %s", outPath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat output path: %w", err)
	}
	outRes := resolvePath(outPath)
	for _, inp := range inputPaths {
		if strings.TrimSpace(inp) == "" {
			continue
		}
		inpRes := resolvePath(inp)
		if pathsOverlap(outRes, inpRes) {
			return fmt.Errorf("output path %s must not overlap input path %s", outPath, inp)
		}
	}
	return nil
}

func resolvePath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	cur := filepath.Clean(abs)
	var tail []string
	for {
		if res, rerr := filepath.EvalSymlinks(cur); rerr == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				res = filepath.Join(res, tail[i])
			}
			return res
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func pathsOverlap(a, b string) bool {
	return pathWithin(a, b) || pathWithin(b, a) ||
		pathWithin(strings.ToLower(a), strings.ToLower(b)) ||
		pathWithin(strings.ToLower(b), strings.ToLower(a))
}

func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func writeAtomicFile(outPath string, data []byte) error {
	dir := filepath.Dir(outPath)
	tmp, err := os.CreateTemp(dir, ".eval-report-*")
	if err != nil {
		return fmt.Errorf("stage output %s: %w", outPath, err)
	}
	tmpName := tmp.Name()
	cleanup := func(cause error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return cause
	}
	if _, err := tmp.Write(data); err != nil {
		return cleanup(fmt.Errorf("write output %s: %w", outPath, err))
	}
	if err := tmp.Chmod(0o644); err != nil {
		return cleanup(fmt.Errorf("chmod output %s: %w", outPath, err))
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close output %s: %w", outPath, err)
	}
	if err := os.Rename(tmpName, outPath); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("publish output %s: %w", outPath, err)
	}
	return nil
}
