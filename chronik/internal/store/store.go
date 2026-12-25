// Package store keeps measurements and events in SQLite.
//
// Measurements are collected in memory and written together (Flush);
// every query writes first so that nothing is missing. The 15-minute
// aggregation happens while writing, not in a separate run.
//
// The table and column names of the database file are German (serien, roh,
// dicht, ereignisse, tokens, werte): they are the on-disk format and stay as
// they are so that a downgrade keeps working.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	// RawDays: how long the raw values stay.
	RawDays = 31
	// Dense is the width of the aggregation in seconds.
	Dense = 900
	// maxBuffer: at the latest then it is written.
	maxBuffer = 5000
)

// Point is one measurement.
type Point struct {
	Series string
	Unit   string
	T      int64
	Value  float64
}

// Store is the database. All methods are safe for concurrent use.
type Store struct {
	db   *sql.DB
	path string
	Now  func() time.Time

	mu         sync.Mutex // buffer and series directory
	buffer     []Point
	seriesList map[string]int64 // name -> id; 0 = not written yet

	write sync.Mutex // one write / one cleanup round at a time

	countMu sync.Mutex
	countT  time.Time
	zPoints int64
	zEvent  int64
}

const schema = `
CREATE TABLE IF NOT EXISTS serien(id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE,
  einheit TEXT NOT NULL DEFAULT '', erste INTEGER NOT NULL, letzte INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS roh(serie INTEGER NOT NULL, t INTEGER NOT NULL, wert REAL NOT NULL,
  PRIMARY KEY(serie,t)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS dicht(serie INTEGER NOT NULL, t INTEGER NOT NULL, n INTEGER NOT NULL,
  summe REAL NOT NULL, max REAL NOT NULL, PRIMARY KEY(serie,t)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS ereignisse(id INTEGER PRIMARY KEY AUTOINCREMENT, t INTEGER NOT NULL,
  art TEXT NOT NULL, daten TEXT NOT NULL, schluessel TEXT UNIQUE);
CREATE INDEX IF NOT EXISTS ereignisse_art_t ON ereignisse(art,t);
CREATE INDEX IF NOT EXISTS ereignisse_t ON ereignisse(t);
CREATE TABLE IF NOT EXISTS tokens(name TEXT PRIMARY KEY, hash TEXT NOT NULL UNIQUE,
  erstellt INTEGER NOT NULL, zuletzt INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS werte(k TEXT PRIMARY KEY, v TEXT NOT NULL);
`

// Open opens or creates the database. The directory must exist.
func Open(path string) (*Store, error) {
	if st, err := os.Stat(filepath.Dir(path)); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("data directory %s is missing", filepath.Dir(path))
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", OmitHost: true, Path: path}).String())
	if err != nil {
		return nil, err
	}
	// one connection: little memory, no locked database
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{db: db, path: path, Now: time.Now, seriesList: map[string]int64{}}
	// auto_vacuum only works when set before the first write
	for _, q := range []string{
		"PRAGMA busy_timeout=5000",
		"PRAGMA auto_vacuum=INCREMENTAL",
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA cache_size=-1024",
		"PRAGMA journal_size_limit=4194304",
		schema,
	} {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if err := migrateNames(db); err != nil {
		// not fatal: the old names stay and keep working for the reader
		log.Printf("renaming stored names failed (kept as they are): %v", err)
	}
	rows, err := db.Query("SELECT name, id FROM serien")
	if err != nil {
		db.Close()
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		var id int64
		if err := rows.Scan(&n, &id); err != nil {
			db.Close()
			return nil, err
		}
		s.seriesList[n] = id
	}
	return s, rows.Err()
}

// Close writes the buffer and closes.
func (s *Store) Close() error {
	err := s.Flush()
	return errors.Join(err, s.db.Close())
}

// Add puts measurements into the buffer.
func (s *Store) Add(ps ...Point) error {
	s.mu.Lock()
	for _, p := range ps {
		if math.IsNaN(p.Value) || math.IsInf(p.Value, 0) {
			continue
		}
		if _, ok := s.seriesList[p.Series]; !ok {
			s.seriesList[p.Series] = 0
		}
		s.buffer = append(s.buffer, p)
	}
	full := len(s.buffer) >= maxBuffer
	s.mu.Unlock()
	if full {
		return s.Flush()
	}
	return nil
}

// SeriesCount counts the known series with this prefix; new among them are the
// names from names that do not exist yet.
func (s *Store) SeriesCount(prefix string, names []string) (present, new int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for n := range s.seriesList {
		if strings.HasPrefix(n, prefix) {
			present++
		}
	}
	seen := map[string]bool{}
	for _, n := range names {
		if _, ok := s.seriesList[n]; !ok && !seen[n] {
			seen[n] = true
			new++
		}
	}
	return
}

// Flush writes the buffer in one transaction.
func (s *Store) Flush() error {
	s.write.Lock()
	defer s.write.Unlock()
	return s.flush()
}

func (s *Store) flush() (err error) {
	s.mu.Lock()
	ps := s.buffer
	s.buffer = nil
	s.mu.Unlock()
	if len(ps) == 0 {
		return nil
	}
	defer func() {
		if err != nil { // try again, but do not collect without limit
			s.mu.Lock()
			if len(ps)+len(s.buffer) <= 4*maxBuffer {
				s.buffer = append(ps, s.buffer...)
			}
			s.mu.Unlock()
		}
	}()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	series, err := tx.Prepare(`INSERT INTO serien(name,einheit,erste,letzte) VALUES(?,?,?,?)
		ON CONFLICT(name) DO UPDATE SET erste=min(erste,excluded.erste), letzte=max(letzte,excluded.letzte),
		einheit=CASE WHEN excluded.einheit='' THEN einheit ELSE excluded.einheit END RETURNING id`)
	if err != nil {
		return err
	}
	raw, err := tx.Prepare("INSERT OR IGNORE INTO roh(serie,t,wert) VALUES(?,?,?)")
	if err != nil {
		return err
	}
	dense, err := tx.Prepare(`INSERT INTO dicht(serie,t,n,summe,max) VALUES(?,?,1,?,?)
		ON CONFLICT(serie,t) DO UPDATE SET n=n+1, summe=summe+excluded.summe, max=max(max,excluded.max)`)
	if err != nil {
		return err
	}
	type span struct {
		unit        string
		first, last int64
	}
	sp := map[string]*span{}
	for _, p := range ps {
		v := sp[p.Series]
		if v == nil {
			sp[p.Series] = &span{p.Unit, p.T, p.T}
			continue
		}
		v.first, v.last = min(v.first, p.T), max(v.last, p.T)
	}
	ids := map[string]int64{}
	for name, v := range sp {
		var id int64
		if err := series.QueryRow(name, v.unit, v.first, v.last).Scan(&id); err != nil {
			return err
		}
		ids[name] = id
	}
	rawFrom := s.Now().Unix() - RawDays*86400
	for _, p := range ps {
		id := ids[p.Series]
		if p.T >= rawFrom {
			r, err := raw.Exec(id, p.T, p.Value)
			if err != nil {
				return err
			}
			// the same point in time does not count twice
			if n, _ := r.RowsAffected(); n == 0 {
				continue
			}
		}
		if _, err := dense.Exec(id, p.T-p.T%Dense, p.Value, p.Value); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.mu.Lock()
	for n, id := range ids {
		s.seriesList[n] = id
	}
	s.mu.Unlock()
	return nil
}

// Series describes a measurement series.
type Series struct {
	Name  string `json:"name"`
	Unit  string `json:"unit"`
	First int64  `json:"first"`
	Last  int64  `json:"last"`
}

// SeriesList lists the series with this prefix.
func (s *Store) SeriesList(prefix string) ([]Series, error) {
	if err := s.Flush(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query("SELECT name,einheit,erste,letzte FROM serien WHERE substr(name,1,length(?1))=?1 ORDER BY name", prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Series{}
	for rows.Next() {
		var x Series
		if err := rows.Scan(&x.Name, &x.Unit, &x.First, &x.Last); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

var levels = []int64{60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600, 43200, 86400, 2 * 86400, 7 * 86400}

// MaxPerSeries: at most this many points a query returns per series.
const MaxPerSeries = 600

// Step chooses the resolution for the period.
func (s *Store) Step(from, to, wanted int64) int64 {
	needed := (to - from + MaxPerSeries - 1) / MaxPerSeries
	sch := max(wanted, needed, 60)
	if wanted <= 0 || sch != wanted {
		found := false
		for _, st := range levels {
			if st >= sch {
				sch, found = st, true
				break
			}
		}
		if !found {
			sch = (sch + 86399) / 86400 * 86400
		}
	}
	// older times exist only aggregated
	if sch < Dense && from < s.Now().Unix()-RawDays*86400 {
		sch = Dense
	}
	if sch >= Dense {
		sch = (sch + Dense - 1) / Dense * Dense
	}
	return sch
}

// Value is [t, mean, max].
type Value struct {
	T         int64
	Mean, Max float64
}

// Points returns the values of the series, aggregated to step seconds.
func (s *Store) Points(names []string, from, to, step int64) (int64, map[string][]Value, error) {
	if err := s.Flush(); err != nil {
		return 0, nil, err
	}
	step = s.Step(from, to, step)
	q := `SELECT (t/?1)*?1 AS b, avg(wert), max(wert) FROM roh WHERE serie=?2 AND t>=?3 AND t<=?4 GROUP BY b ORDER BY b`
	lo := from
	if step >= Dense {
		q = `SELECT (t/?1)*?1 AS b, sum(summe)/sum(n), max(max) FROM dicht WHERE serie=?2 AND t>=?3 AND t<=?4 GROUP BY b ORDER BY b`
		lo = from - from%Dense
	}
	out := map[string][]Value{}
	for _, n := range names {
		out[n] = []Value{}
		s.mu.Lock()
		id := s.seriesList[n]
		s.mu.Unlock()
		if id == 0 {
			continue
		}
		rows, err := s.db.Query(q, step, id, lo, to)
		if err != nil {
			return 0, nil, err
		}
		for rows.Next() {
			var w Value
			if err := rows.Scan(&w.T, &w.Mean, &w.Max); err != nil {
				rows.Close()
				return 0, nil, err
			}
			out[n] = append(out[n], w)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return 0, nil, err
		}
	}
	return step, out, nil
}
