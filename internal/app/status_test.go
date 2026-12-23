package app

import (
	"testing"
	"time"

	"github.com/Prime-Cave/anti-freeze/internal/analyzer"
	"github.com/Prime-Cave/anti-freeze/internal/collector"
	"github.com/Prime-Cave/anti-freeze/internal/machine"
	"github.com/Prime-Cave/anti-freeze/internal/store"
)

const gib = uint64(1) << 30

func TestReportFromSampleFreshness(t *testing.T) {
	now := time.Now()
	x := store.Sample{Time: now.Add(-4 * time.Second), MemTotal: 16 * gib, MemUsed: 10 * gib,
		SwapUsed: 1 * gib, DiskFree: 80 * gib, Pressure: int(collector.PressureWarn), SpareRoom: 9 * gib, State: analyzer.Tight}

	r, ok := ReportFromSample(x, now)
	if !ok {
		t.Fatal("a 4-second-old sample should count as fresh")
	}
	if r.Source != "app" || r.State != analyzer.Tight || r.Label != "Getting tight" ||
		r.SpareRoomBytes != 9*gib || r.SpareMemoryBytes != 6*gib || r.Pressure != "warn" || r.Schema != ReportSchema {
		t.Fatalf("report = %+v", r)
	}

	x.Time = now.Add(-FreshFor - time.Second)
	if _, ok := ReportFromSample(x, now); ok {
		t.Fatal("a sample older than FreshFor must not speak for the app")
	}
	x.Time = now.Add(time.Hour) // the clock was set back
	if _, ok := ReportFromSample(x, now); ok {
		t.Fatal("a sample from the future must not speak for the app")
	}
}

func TestLiveReport(t *testing.T) {
	th := machine.Profile{MemoryBytes: 16 * gib, DiskBytes: 500 * gib}.Defaults()
	now := time.Now()
	snap := collector.Snapshot{
		Time:     now,
		Memory:   collector.Memory{Total: 16 * gib, Used: 12 * gib, Free: 1 * gib, Purgeable: 1 * gib},
		Swap:     collector.Swap{Used: 2 * gib},
		Pressure: collector.PressureNormal,
		Disk:     collector.Disk{Total: 500 * gib, Available: 100 * gib},
	}
	r := LiveReport(snap, th, now)
	if r.Source != "live" || r.State != analyzer.OK || r.SpareMemoryBytes != 4*gib {
		t.Fatalf("normal pressure: %+v", r)
	}
	// Spare room adds the swap the Mac can still take: budget 8 GB − 2 GB used.
	if r.SpareRoomBytes != 4*gib+6*gib {
		t.Fatalf("spare room = %d, want 10 GB", r.SpareRoomBytes/gib)
	}

	snap.Pressure = collector.PressureWarn
	if r := LiveReport(snap, th, now); r.State != analyzer.Tight || len(r.Causes) == 0 {
		t.Fatalf("warn pressure: %+v", r)
	}
	snap.Disk.Available = 1 * gib
	if r := LiveReport(snap, th, now); r.State != analyzer.Critical {
		t.Fatalf("disk below floor: %+v", r)
	}
	// Missing inputs are reported, and count as no room.
	snap = collector.Snapshot{Time: now, Unavailable: []string{"memory", "swap"}, Disk: collector.Disk{Available: 100 * gib}}
	if r := LiveReport(snap, th, now); r.SpareRoomBytes != 0 || len(r.Unavailable) != 2 || r.State != analyzer.Tight {
		t.Fatalf("unavailable inputs: %+v", r)
	}
	// Pressure alone missing is enough to stop an "ok".
	snap = collector.Snapshot{Time: now, Unavailable: []string{"pressure"},
		Memory: collector.Memory{Total: 16 * gib, Used: 4 * gib}, Disk: collector.Disk{Available: 100 * gib}}
	if r := LiveReport(snap, th, now); r.State != analyzer.Tight || r.Causes[len(r.Causes)-1] != CauseUnavailable {
		t.Fatalf("pressure unavailable: %+v", r)
	}
}

func TestFitJobs(t *testing.T) {
	cases := []struct {
		state analyzer.State
		spare uint64
		want  int
	}{
		{analyzer.OK, 13 * gib, 3},    // 13 / 4 = 3
		{analyzer.OK, 2 * gib, 1},     // never below one
		{analyzer.Tight, 40 * gib, 1}, // tight: one at a time
		{analyzer.Critical, 0, 1},
	}
	for _, c := range cases {
		r := Report{State: c.state, SpareMemoryBytes: c.spare}
		r.FitJobs(4*gib, 8)
		if r.JobsThatFit == nil || *r.JobsThatFit != c.want || r.JobSizeBytes != 4*gib {
			t.Errorf("%v with %d GB spare: got %v, want %d", c.state, c.spare/gib, r.JobsThatFit, c.want)
		}
	}
	for _, size := range []uint64{0, 1, MinJobSize - 1, MaxJobSize + 1} {
		r := Report{State: analyzer.OK, SpareMemoryBytes: 64 * gib}
		r.FitJobs(size, 8)
		if r.JobsThatFit != nil {
			t.Errorf("job size %d bytes: jobsThatFit should be left out, got %d", size, *r.JobsThatFit)
		}
	}
}
