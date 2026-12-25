package store

import (
	"errors"
	"os"
	"strconv"
	"time"
)

// Defaults of the retention.
const (
	FallbackAgeDays = 365
	FallbackBytes   = 10 << 30
	MinBytes        = 16 << 20
	MaxAgeDays      = 3650
)

// Retention is the limit and the state.
type Retention struct {
	MaxAgeDays   int   `json:"max_age_days"`
	MaxSizeBytes int64 `json:"max_size_bytes"`
	UsedBytes    int64 `json:"used_bytes"`
	Oldest       int64 `json:"oldest"`
	Points       int64 `json:"points"`
	Events       int64 `json:"events"`
}

// Limits reads the stored limits.
func (s *Store) Limits() (days int, bytes int64) {
	days, bytes = FallbackAgeDays, FallbackBytes
	// stored under the new key; the old German key is read as a fallback
	if v, err := strconv.Atoi(first(s.Remembered("max_age_days"), s.Remembered("max_alter_tage"))); err == nil && v > 0 {
		days = v
	}
	if v, err := strconv.ParseInt(first(s.Remembered("max_size_bytes"), s.Remembered("max_groesse_bytes")), 10, 64); err == nil && v > 0 {
		bytes = v
	}
	return
}

// SetLimits checks and stores the limits.
func (s *Store) SetLimits(days int, bytes int64) error {
	if days < 1 || days > MaxAgeDays {
		return errors.New("max_age_days must be between 1 and 3650")
	}
	if bytes < MinBytes {
		return errors.New("max_size_bytes must be at least 16 MiB")
	}
	// the old keys are written too, so that a downgrade still sees the limits
	return errors.Join(s.Remember("max_age_days", strconv.Itoa(days)),
		s.Remember("max_size_bytes", strconv.FormatInt(bytes, 10)),
		s.Remember("max_alter_tage", strconv.Itoa(days)),
		s.Remember("max_groesse_bytes", strconv.FormatInt(bytes, 10)))
}

// Size is the file including the WAL.
func (s *Store) Size() int64 {
	var n int64
	for _, p := range []string{s.path, s.path + "-wal"} {
		if st, err := os.Stat(p); err == nil {
			n += st.Size()
		}
	}
	return n
}

// Usage returns limits and usage. Counting happens at most every 10 minutes
// (on small devices counting many values takes a while).
func (s *Store) Usage() (Retention, error) {
	var a Retention
	if err := s.Flush(); err != nil {
		return a, err
	}
	a.MaxAgeDays, a.MaxSizeBytes = s.Limits()
	a.UsedBytes = s.Size()
	err := s.db.QueryRow(`SELECT coalesce(min(x),0) FROM (SELECT min(erste) AS x FROM serien
		UNION ALL SELECT min(t) FROM ereignisse)`).Scan(&a.Oldest)
	if err != nil {
		return a, err
	}
	s.countMu.Lock()
	defer s.countMu.Unlock()
	if s.countT.IsZero() || time.Since(s.countT) > 10*time.Minute {
		err = s.db.QueryRow("SELECT (SELECT count(*) FROM roh)+(SELECT count(*) FROM dicht), (SELECT count(*) FROM ereignisse)").
			Scan(&s.zPoints, &s.zEvent)
		if err != nil {
			return a, err
		}
		s.countT = time.Now()
	}
	a.Points, a.Events = s.zPoints, s.zEvent
	return a, nil
}

func (s *Store) counterDiscard() {
	s.countMu.Lock()
	s.countT = time.Time{}
	s.countMu.Unlock()
}

func (s *Store) seriesListList() (map[int64]string, error) {
	rows, err := s.db.Query("SELECT id,name FROM serien")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[int64]string{}
	for rows.Next() {
		var id int64
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		m[id] = n
	}
	return m, rows.Err()
}

// pointsBefore deletes per series (by the primary key) everything before the limits
// and removes empty series.
func (s *Store) pointsBefore(rawBefore, denseBefore int64) error {
	m, err := s.seriesListList()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var empty []string
	for id, name := range m {
		if _, err := tx.Exec("DELETE FROM roh WHERE serie=? AND t<?", id, rawBefore); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM dicht WHERE serie=? AND t<?", id, denseBefore); err != nil {
			return err
		}
		var first *int64
		err := tx.QueryRow(`SELECT min(x) FROM (SELECT min(t) AS x FROM roh WHERE serie=?1
			UNION ALL SELECT min(t) FROM dicht WHERE serie=?1)`, id).Scan(&first)
		if err != nil {
			return err
		}
		if first == nil {
			empty = append(empty, name)
			_, err = tx.Exec("DELETE FROM serien WHERE id=?", id)
		} else {
			// dense starts at the beginning of the quarter-hour window, so never move back
			_, err = tx.Exec("UPDATE serien SET erste=max(erste,?) WHERE id=?", *first, id)
		}
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.mu.Lock()
	for _, n := range empty {
		delete(s.seriesList, n)
	}
	// series that are still in the buffer stay known
	for _, p := range s.buffer {
		if _, ok := s.seriesList[p.Series]; !ok {
			s.seriesList[p.Series] = 0
		}
	}
	s.mu.Unlock()
	return nil
}

func (s *Store) release() error {
	// incremental_vacuum frees one page per step: fetch all rows
	rows, err := s.db.Query("PRAGMA incremental_vacuum")
	if err != nil {
		return err
	}
	for rows.Next() {
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	_, err = s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

// Cleanup enforces age and size.
func (s *Store) Cleanup() error {
	s.write.Lock()
	defer s.write.Unlock()
	if err := s.flush(); err != nil {
		return err
	}
	defer s.counterDiscard()
	days, limit := s.Limits()
	now := s.Now().Unix()
	old := now - int64(days)*86400
	rawOld := max(old, now-RawDays*86400)
	if err := s.pointsBefore(rawOld, old-old%Dense); err != nil {
		return err
	}
	if _, err := s.db.Exec("DELETE FROM ereignisse WHERE t<?", old); err != nil {
		return err
	}
	if err := s.release(); err != nil {
		return err
	}

	// size: first the oldest measurements (a tenth of the time per round),
	// then the oldest events
	for round := 0; round < 100 && s.Size() > limit; round++ {
		var from, to *int64
		if err := s.db.QueryRow("SELECT min(erste), max(letzte) FROM serien").Scan(&from, &to); err != nil {
			return err
		}
		if from != nil {
			cut := *from + max((*to-*from)/10, Dense)
			if err := s.pointsBefore(cut, cut); err != nil {
				return err
			}
		} else {
			r, err := s.db.Exec(`DELETE FROM ereignisse WHERE id IN (SELECT id FROM ereignisse ORDER BY t, id
				LIMIT (SELECT max(count(*)/10,1) FROM ereignisse))`)
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n == 0 {
				break
			}
		}
		if err := s.release(); err != nil {
			return err
		}
	}
	return nil
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
