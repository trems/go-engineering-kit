// Command replay deterministically replays the behavioral regression corpus
// offline and writes an evidence JSON report (and optional semantic packets).
//
// Exit codes: 0 all expectations met, 1 expectation mismatch, 2 setup error
// or invalid flags.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	br "github.com/trems/go-engineering-kit/tests/behavioralreview"
)

func main() {
	kitRoot := flag.String("kit-root", ".", "go-engineering-kit root directory")
	corpus := flag.String("corpus", "fixtures/behavioral-review", "corpus directory (relative to kit-root unless absolute)")
	gek := flag.String("gek", "", "explicit path to the gek binary (no fallback when set)")
	caseID := flag.String("case", "", "replay only the named case directory")
	evidenceOut := flag.String("evidence-out", "", "write the JSON RunReport here instead of stdout")
	packetOut := flag.String("packet-out", "", "write one semantic packet JSON per variant here")
	flag.Parse()

	opts := br.ReplayOptions{KitRoot: *kitRoot, GekBin: *gek, PacketDir: *packetOut}
	if *corpus != "" {
		opts.CorpusDir = resolve(*kitRoot, *corpus)
	}

	var rep br.RunReport
	if *caseID != "" {
		caseDir := resolve(*kitRoot, *caseID)
		if !isDir(caseDir) {
			caseDir = filepath.Join(opts.CorpusDir, *caseID)
		}
		if !isDir(caseDir) {
			fmt.Fprintf(os.Stderr, "replay: case %q not found\n", *caseID)
			os.Exit(2)
		}
		// BuildReport is the shared summary/exit/tool-version authority used
		// by full replays too, so single-case evidence cannot diverge.
		rep = br.BuildReport(opts, []br.CaseResult{br.RunCase(opts, caseDir)})
	} else {
		rep = br.RunCorpus(opts)
	}

	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "replay: marshal report: %v\n", err)
		os.Exit(2)
	}
	if *evidenceOut != "" {
		if err := os.WriteFile(*evidenceOut, data, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "replay: write evidence: %v\n", err)
			os.Exit(2)
		}
		fmt.Printf("corpus replay: %d cases, %d passed, %d failed, %d setup errors\n",
			rep.Summary.TotalCases, rep.Summary.Passed, rep.Summary.Failed, rep.Summary.SetupErrors)
	} else {
		fmt.Println(string(data))
	}
	os.Exit(rep.ExitCode)
}

// resolve resolves p relative to kitRoot when it is not already absolute.
func resolve(kitRoot, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(kitRoot, p))
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}
