package app

import (
	"time"

	"github.com/Prime-Cave/anti-freeze/internal/analyzer"
	"github.com/Prime-Cave/anti-freeze/internal/collector"
	"github.com/Prime-Cave/anti-freeze/internal/machine"
	"github.com/Prime-Cave/anti-freeze/internal/store"
)

// ReportSchema is the version of the status command's JSON. Raise it only
// when a field changes meaning or goes away; adding fields keeps it.
const ReportSchema = 1

// FreshFor is how old the running app's latest sample may be and still be
// reported as the app's verdict (three missed samples).
const FreshFor = 3 * SlowInterval

// Report is what `anti-freeze status` prints, for scripts and other tools
// that want to know whether the Mac has room for more work.
type Report struct {
	Schema int `json:"schema"`
	// Source is "app" when this is the running app's own verdict (with its
	// trends and 60-second hold), or "live" when Anti-Freeze isn't running
	// and this is a one-off reading that can't see trends.
	Source     string         `json:"source"`
	Time       time.Time      `json:"time"`
	AgeSeconds float64        `json:"ageSeconds"`
	State      analyzer.State `json:"state"` // ok | tight | critical
	Label      string         `json:"label"`
	// SpareRoomBytes is the menu bar's "to spare" number: spare memory plus
	// the swap the Mac can still take comfortably.
	SpareRoomBytes uint64 `json:"spareRoomBytes"`
	// SpareMemoryBytes leaves swap out: memory not in use right now.
	SpareMemoryBytes uint64           `json:"spareMemoryBytes"`
	SwapUsedBytes    uint64           `json:"swapUsedBytes"`
	DiskFreeBytes    uint64           `json:"diskFreeBytes"`
	Pressure         string           `json:"pressure"`
	Causes           []analyzer.Cause `json:"causes,omitempty"`
	Unavailable      []string         `json:"unavailable,omitempty"`
	JobsThatFit      *int             `json:"jobsThatFit,omitempty"`
	JobSizeBytes     uint64           `json:"jobSizeBytes,omitempty"`
}

// ThresholdsFor works out the thresholds the app judges against: the
// machine's defaults, scaled by the sensitivity setting, then made more
// cautious by learning from past slowdowns. st may be nil.
func ThresholdsFor(p machine.Profile, sensitivity string, st *store.Store) machine.Thresholds {
	def := p.Defaults().Apply(machine.Sensitivity(sensitivity))
	if st == nil {
		return def
	}
	since := st.HistoryStart()
	if since.IsZero() {
		return def
	}
	eps, err := st.Episodes(time.Now().Add(-store.EpisodeRetention), time.Now())
	if err != nil {
		return def
	}
	return analyzer.Learn(def, eps, time.Since(since))
}

// StoredSensitivity reads the sensitivity setting from st (nil: default).
func StoredSensitivity(st *store.Store) string {
	if st == nil {
		return DefaultSettings().Sensitivity
	}
	return loadSettings(st.Settings()).Sensitivity
}

// ReportFromSample turns the running app's latest stored sample into a
// report. ok is false when the sample is too old to speak for the app.
func ReportFromSample(x store.Sample, now time.Time) (Report, bool) {
	age := now.Sub(x.Time)
	// A sample from the future means the clock moved; don't trust it.
	if age > FreshFor || age < -SlowInterval {
		return Report{}, false
	}
	age = max(age, 0)
	return Report{
		Schema: ReportSchema, Source: "app", Time: x.Time, AgeSeconds: age.Seconds(),
		State: x.State, Label: x.State.Label(),
		SpareRoomBytes:   x.SpareRoom,
		SpareMemoryBytes: sub(x.MemTotal, x.MemUsed),
		SwapUsedBytes:    x.SwapUsed, DiskFreeBytes: x.DiskFree,
		Pressure: collector.Pressure(x.Pressure).String(),
	}, true
}

// CauseUnavailable marks a live report made tight because macOS refused the
// memory or pressure reading.
const CauseUnavailable analyzer.Cause = "readings-unavailable"

// LiveReport judges one snapshot on its own. It applies every rule that
// needs no history (memory pressure, free disk); swap growth and the
// forecast need minutes of samples, so only the running app can see them.
func LiveReport(s collector.Snapshot, th machine.Thresholds, now time.Time) Report {
	room := analyzer.ComputeSpareRoom(s, th)
	state, causes := analyzer.Evaluate(analyzer.Inputs{Snapshot: s, Thresholds: th})
	// Without memory or pressure readings there is no way to know the Mac
	// has room, so never answer ok: a script would start more work blind.
	if (!s.Has("memory") || !s.Has("pressure")) && state < analyzer.Tight {
		state = analyzer.Tight
		causes = append(causes, CauseUnavailable)
	}
	r := Report{
		Schema: ReportSchema, Source: "live", Time: s.Time, AgeSeconds: max(now.Sub(s.Time).Seconds(), 0),
		State: state, Label: state.Label(), Causes: causes,
		SpareRoomBytes:   room.Total,
		SpareMemoryBytes: room.Free + room.Reclaimable + room.Purgeable,
		SwapUsedBytes:    s.Swap.Used, DiskFreeBytes: s.Disk.Available,
		Pressure: s.Pressure.String(), Unavailable: s.Unavailable,
	}
	return r
}

// MinJobSize and MaxJobSize bound --job-gb, so a typo can't turn into
// thousands of parallel jobs.
const (
	MinJobSize = 256 << 20 // 0.25 GB
	MaxJobSize = 1 << 40   // 1024 GB
)

// FitJobs fills in how many jobs of size bytes to run at once. It counts
// spare memory only, never swap: work that spills into swap is what makes
// a Mac slow. When the state is ok it is however many fit, at least 1 and
// at most maxJobs (the processor count); when the Mac is getting tight or a
// slowdown is likely, it is 1. Sizes outside MinJobSize..MaxJobSize are
// ignored.
func (r *Report) FitJobs(size uint64, maxJobs int) {
	if size < MinJobSize || size > MaxJobSize {
		return
	}
	n := 1
	if r.State == analyzer.OK {
		n = int(min(r.SpareMemoryBytes/size, uint64(max(maxJobs, 1))))
		n = max(n, 1)
	}
	r.JobsThatFit = &n
	r.JobSizeBytes = size
}

func sub(a, b uint64) uint64 {
	if a > b {
		return a - b
	}
	return 0
}
