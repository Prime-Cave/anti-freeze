package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"time"

	"github.com/Prime-Cave/anti-freeze/internal/app"
	"github.com/Prime-Cave/anti-freeze/internal/collector"
	"github.com/Prime-Cave/anti-freeze/internal/machine"
	"github.com/Prime-Cave/anti-freeze/internal/store"
)

// runStatus prints whether the Mac has room for more work, as JSON, for
// build scripts and other tools:
//
//	anti-freeze status                 the verdict
//	anti-freeze status --job-gb 4      also how many 4 GB jobs to run at once
//
// When the menu bar app is running it reports the app's own verdict, read
// from its history without writing anything. Otherwise it takes one live
// reading. Exit status is 0 with JSON on stdout, or 1 with an error on
// stderr; callers should treat any failure as "run one job".
func runStatus(args []string) int {
	var jobSize uint64
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--job-gb":
			if i+1 >= len(args) {
				return statusUsage()
			}
			gb, err := strconv.ParseFloat(args[i+1], 64)
			// Written so NaN fails too (every comparison with NaN is false).
			if err != nil || !(gb >= 0.25 && gb <= 1024) {
				return statusUsage()
			}
			jobSize = uint64(gb * (1 << 30))
			i++
		default:
			return statusUsage()
		}
	}

	now := time.Now()
	var st *store.Store
	if path, err := store.DefaultPath(); err == nil {
		if s, err := store.OpenReadOnly(path); err == nil {
			st = s
			defer func() { _ = st.Close() }()
		} else if !errors.Is(err, store.ErrNoHistory) {
			fmt.Fprintln(os.Stderr, "status: not using history:", err)
		}
	}

	var rep app.Report
	fresh := false
	if st != nil {
		if x, ok, err := st.LatestSample(); err == nil && ok {
			rep, fresh = app.ReportFromSample(x, now)
		}
	}
	if !fresh {
		c := collector.NewNative()
		snap, err := c.System()
		if err != nil {
			fmt.Fprintln(os.Stderr, "status:", err)
			return 1
		}
		th := app.ThresholdsFor(machine.Detect(c), app.StoredSensitivity(st), st)
		rep = app.LiveReport(snap, th, now)
	}
	rep.FitJobs(jobSize, runtime.NumCPU())

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		fmt.Fprintln(os.Stderr, "status:", err)
		return 1
	}
	return 0
}

func statusUsage() int {
	fmt.Fprintln(os.Stderr, "usage: anti-freeze status [--job-gb N]   (N from 0.25 to 1024)")
	return 1
}
