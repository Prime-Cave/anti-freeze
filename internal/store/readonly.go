package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Prime-Cave/anti-freeze/internal/analyzer"
)

// ErrNoHistory means there is no database yet (Anti-Freeze has never run).
var ErrNoHistory = errors.New("no history yet")

// ErrSchema means the database was written by a different version of
// Anti-Freeze, so a read-only reader can't trust its columns.
var ErrSchema = errors.New("history is from a different version")

// OpenReadOnly opens an existing database for reading only, for the status
// command. Unlike Open it creates no folder or file, runs no migrations and
// never writes, so it is safe to use while the app is running, including
// an app of another version.
func OpenReadOnly(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNoHistory
		}
		return nil, err
	}
	// mode=ro opens the file read-only; query_only makes SQLite itself refuse
	// any write on top of that.
	dsn := fileURI(path) + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		_ = db.Close()
		return nil, err
	}
	if v != SchemaVersion {
		_ = db.Close()
		return nil, fmt.Errorf("%w (schema %d, expected %d)", ErrSchema, v, SchemaVersion)
	}
	return &Store{path: path, db: db, MaxBytes: DefaultMaxBytes, TenMinRetention: TenMinRetention}, nil
}

// fileURI turns a path into a SQLite "file:" URI. Characters that would
// end the path early (?, #) or start an escape (%) are percent-encoded, so a
// folder name can never add or override options such as mode=ro.
func fileURI(path string) string {
	r := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")
	return "file:" + r.Replace(path)
}

// LatestSample returns the newest raw sample, if any.
func (s *Store) LatestSample() (Sample, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return Sample{}, false, errClosed
	}
	var ts, mt, mu, mc, su, df, sr int64
	var pressure, thermal, state int
	var cpu float64
	var top sql.NullString
	err := s.db.QueryRow(`SELECT ts, mem_total, mem_used, mem_compressed, swap_used, disk_free,
	   pressure, cpu, thermal, spare_room, state, top_app FROM samples ORDER BY ts DESC LIMIT 1`).
		Scan(&ts, &mt, &mu, &mc, &su, &df, &pressure, &cpu, &thermal, &sr, &state, &top)
	if errors.Is(err, sql.ErrNoRows) {
		return Sample{}, false, nil
	}
	if err != nil {
		return Sample{}, false, err
	}
	return Sample{
		Time: time.UnixMilli(ts), MemTotal: uint64(mt), MemUsed: uint64(mu), MemCompressed: uint64(mc),
		SwapUsed: uint64(su), DiskFree: uint64(df), Pressure: pressure, CPU: cpu, Thermal: thermal,
		SpareRoom: uint64(sr), State: analyzer.State(state), TopApp: top.String,
	}, true, nil
}
