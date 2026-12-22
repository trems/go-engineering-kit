// Command report renders a legacy job report line to a file.
package main

import (
	"fmt"
	"os"

	"example.com/fixtures/brownfield-legacy/internal/legacy"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: report <task-id> <output-path>")
		os.Exit(2)
	}
	id, err := legacy.ParseTaskID(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "report:", err)
		os.Exit(1)
	}
	line := fmt.Sprintf("task=%s status=%s", legacy.NormalizeTaskID(id), legacy.JobStatusName(1))
	if err := legacy.WriteReport(os.Args[2], line); err != nil {
		fmt.Fprintln(os.Stderr, "report:", err)
		os.Exit(1)
	}
}
