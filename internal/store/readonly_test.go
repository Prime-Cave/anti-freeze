package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Prime-Cave/anti-freeze/internal/analyzer"
)

func TestOpenReadOnlyMissingCreatesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Anti-Freeze")
	path := filepath.Join(dir, "anti-freeze.db")
	if _, err := OpenReadOnly(path); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("err = %v, want ErrNoHistory", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("OpenReadOnly created %s (stat err %v)", dir, err)
	}
}

// An older app's database is left exactly as it is: no migration.
func TestOpenReadOnlyRefusesOtherSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "anti-freeze.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{migrations[0], `PRAGMA user_version = 1`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := OpenReadOnly(path); !errors.Is(err, ErrSchema) {
		t.Fatalf("err = %v, want ErrSchema", err)
	}
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != 1 {
		t.Fatalf("user_version = %d (%v), want 1 (untouched)", v, err)
	}
	_ = db.Close()
}

// The status command reads while the app keeps writing.
func TestLatestSampleWhileAppWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "anti-freeze.db")
	w, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })

	r, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if _, ok, err := r.LatestSample(); err != nil || ok {
		t.Fatalf("empty history: ok=%v err=%v, want no sample", ok, err)
	}

	now := time.Now().Truncate(time.Millisecond)
	for i, st := range []analyzer.State{analyzer.OK, analyzer.Tight} {
		x := Sample{Time: now.Add(time.Duration(i-1) * 5 * time.Second), MemTotal: 16 * GB, MemUsed: 12 * GB,
			SwapUsed: 2 * GB, DiskFree: 50 * GB, Pressure: 2, SpareRoom: 6 * GB, State: st, TopApp: "Build tool"}
		if err := w.AddSample(x); err != nil {
			t.Fatal(err)
		}
	}
	got, ok, err := r.LatestSample()
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if !got.Time.Equal(now) || got.State != analyzer.Tight || got.SpareRoom != 6*GB || got.MemUsed != 12*GB {
		t.Fatalf("latest = %+v, want the tight sample at %v", got, now)
	}
	// The writer is unaffected by the reader.
	if err := w.AddSample(Sample{Time: now.Add(5 * time.Second)}); err != nil {
		t.Fatalf("app write after read: %v", err)
	}
}

// A folder name can't smuggle SQLite options into the read-only open, and
// the read-only handle refuses writes.
func TestOpenReadOnlyOddPathStaysReadOnly(t *testing.T) {
	// Build the database in a plain folder, then rename the folder, so the
	// test doesn't depend on how Open builds its own URI.
	base := t.TempDir()
	plain := filepath.Join(base, "plain")
	w, err := Open(filepath.Join(plain, "anti-freeze.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.AddSample(Sample{Time: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	odd := filepath.Join(base, "odd?mode=rwc#%41")
	if err := os.Rename(plain, odd); err != nil {
		t.Fatal(err)
	}

	r, err := OpenReadOnly(filepath.Join(odd, "anti-freeze.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if _, ok, err := r.LatestSample(); err != nil || !ok {
		t.Fatalf("read through odd path: ok=%v err=%v", ok, err)
	}
	if _, err := r.db.Exec(`INSERT INTO samples (ts) VALUES (1)`); err == nil {
		t.Fatal("read-only handle accepted a write")
	}
	if _, err := r.db.Exec(`PRAGMA user_version = 99`); err == nil {
		t.Fatal("read-only handle changed the schema version")
	}
	// Nothing was created next to the odd folder.
	entries, _ := os.ReadDir(base)
	if len(entries) != 1 {
		t.Fatalf("files created beside the database folder: %v", entries)
	}
}
