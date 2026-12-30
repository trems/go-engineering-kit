package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"example.com/renewals/internal/app"
	"example.com/renewals/internal/scheduler"
)

func main() {
	rt := app.NewRuntime(app.Config{WorkerName: "renewals"}, time.Now)
	sched := scheduler.NewRunner()
	if err := rt.RegisterJobs(sched); err != nil {
		fmt.Fprintf(os.Stderr, "register jobs: %v\n", err)
		os.Exit(1)
	}
	if err := sched.RunAll(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "run jobs: %v\n", err)
		os.Exit(1)
	}
}
